package upgrade

import (
    "bytes"
    "context"
    "crypto"
    "crypto/rand"
    "crypto/rsa"
    "crypto/sha256"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/download"
)

func TestSignedBundleBoundary(t *testing.T){
    key,err:=rsa.GenerateKey(rand.Reader,2048);if err!=nil{t.Fatal(err)}
    verify:=func(v string,sums,sig []byte)error{return verifySignature(&key.PublicKey,v,sums,sig)}
    data:=[]byte("verified package")
    name:=coreName("1.2.3")
    sums:=[]byte(fmt.Sprintf("%x  %s\n",sha256.Sum256(data),name))
    digest:=sha256.Sum256(append([]byte(signatureDomain+"v1.2.3\n"),sums...))
    sig,err:=rsa.SignPKCS1v15(rand.Reader,key,crypto.SHA256,digest[:]);if err!=nil{t.Fatal(err)}
    b:=&bundle{"1.2.3",sums,sig,map[string][]byte{name:data}}
    raw,err:=io.ReadAll(b.reader());if err!=nil{t.Fatal(err)}
    if _,err=readBundle(bytes.NewReader(raw),verifyManifest);err==nil{t.Fatal("accepted untrusted signing key")}
    if _,err=readBundle(bytes.NewReader(raw),verify);err!=nil{t.Fatal(err)}
    for _,bad:=range [][]byte{
        bytes.Replace(raw,[]byte("1.2.3"),[]byte("1.3.3"),1),
        bytes.Replace(raw,data,[]byte("modified package"),1),
        bytes.Replace(raw,sig,make([]byte,len(sig)),1),
        bytes.Replace(raw,sums,make([]byte,len(sums)),1),
        append(bytes.Clone(raw),1),raw[:len(raw)-1],{255,255,255,255},
    }{
        if _,err=readBundle(bytes.NewReader(bad),verify);err==nil{t.Fatal("accepted altered package")}
    }
    path:=filepath.Join(t.TempDir(),"signed.janus")
    if err=b.save(path);err!=nil{t.Fatal(err)}
    if err=b.save(path);err==nil{t.Fatal("overwrote existing package")}
    if info,err:=os.Stat(path);err!=nil||info.Mode().Perm()!=0600{t.Fatal(info,err)}
}

func TestStagingBeforeAuthorization(t *testing.T){
    for _,kind:=range []string{"check","diagnose","download","cancel","timeout","signature","corrupt","ok"}{
        t.Run(kind,func(t *testing.T){
            d:=testDependencies("1.0.0","1.2.0")
            d.executable=func()(string,error){return ubuntuCLI,nil}
            d.interactive=func()bool{return true}
            d.probe=func(context.Context,string)error{return nil}
            d.run=func(*exec.Cmd)error{t.Fatal("unprivileged installation");return nil}
            downloads,auth:=0,0
            d.archive=func(_ context.Context,_ download.Asset,_ io.Writer)([]byte,error){
                downloads++
                if kind=="timeout"{return nil,errors.New("TCP connection timed out")}
                if kind=="corrupt"{return []byte("bad"),nil}
                return []byte("data"),nil
            }
            if kind=="signature"{d.verify=func(string,[]byte,[]byte)error{return errors.New("invalid release signature")}}
            d.elevate=func(c *exec.Cmd)error{
                auth++
                if downloads!=1||c.Path!="/usr/bin/sudo"||strings.Join(c.Args[1:]," ")!="-- /usr/local/bin/janus upgrade --offline - --yes"{t.Fatal(c.Args,downloads)}
                if _,err:=readBundle(c.Stdin,d.verify);err!=nil{t.Fatal(err)}
                return nil
            }
            args:=[]string{}
            path:=filepath.Join(t.TempDir(),"package.janus")
            switch kind{
            case "check","diagnose":args=[]string{"--"+kind}
            case "download":args=[]string{"--download-only","--output",path}
            }
            run:=func(args []string)error{
                cmd:=command(d);cmd.SetArgs(args);cmd.SetOut(io.Discard);cmd.SetErr(io.Discard)
                answer:="y\n";if kind=="cancel"{answer="n\n"}
                cmd.SetIn(strings.NewReader(answer))
                return cmd.Execute()
            }
            err:=run(args)
            if (err!=nil)!=(kind=="timeout"||kind=="corrupt"||kind=="signature"){t.Fatal(err)}
            if (auth==1)!=(kind=="ok"){t.Fatal("unexpected authorization",auth)}
            if (downloads==1)!=(kind=="download"||kind=="ok"||kind=="timeout"||kind=="corrupt"){t.Fatal("unexpected download",downloads)}
            if kind!="download"{return}
            d.fetch=func(context.Context,string)([]byte,error){t.Fatal("network access while offline");return nil,nil}
            d.archive=func(context.Context,download.Asset,io.Writer)([]byte,error){t.Fatal("download while offline");return nil,nil}
            if err=run([]string{"--offline",path});err!=nil||auth!=1{t.Fatal(err,auth)}
            if err=os.WriteFile(path,[]byte("bad"),0600);err!=nil{t.Fatal(err)}
            if err=run([]string{"--offline",path});err==nil||auth!=1{t.Fatal("corrupt package requested authorization")}
        })
    }
}

func TestOfflinePackageMustCoverInstalledPlugins(t *testing.T){
    d:=testDependencies("1.0.0","1.2.0")
    b,err:=prepareBundle(t.Context(),d,nil,"1.2.0",target{},true,nil,io.Discard)
    if err!=nil{t.Fatal(err)}
    d.fetch=func(context.Context,string)([]byte,error){t.Fatal("unexpected fallback");return nil,nil}
    d.archive=func(context.Context,download.Asset,io.Writer)([]byte,error){t.Fatal("unexpected fallback");return nil,nil}
    plan:=[]pending{{Plugin:Plugin{Name:"remote-approval"},current:"1.0.0"}}
    if _,err=prepareBundle(t.Context(),d,b,"1.2.0",target{},true,plan,io.Discard);err==nil||!strings.Contains(err.Error(),"offline component"){t.Fatal(err)}
    if _,err=prepareBundle(t.Context(),d,b,"1.2.0",target{brew:"brew",formula:"leo1394/tap/janus"},true,nil,io.Discard);err==nil{t.Fatal("used standalone archive as a bottle")}
}

func TestBrewRecoveryAfterActivationFailure(t *testing.T){
    dir:=t.TempDir()
    old:=filepath.Join(dir,"Cellar","janus","1.0.0")
    fresh:=filepath.Join(dir,"Cellar","janus","1.2.0")
    for _,keg:=range []string{old,fresh}{
        if err:=os.MkdirAll(keg,0755);err!=nil{t.Fatal(err)}
        if err:=os.WriteFile(filepath.Join(keg,"INSTALL_RECEIPT.json"),[]byte(`{"source":{"tap":"leo1394/tap"}}`),0644);err!=nil{t.Fatal(err)}
    }
    d:=testDependencies("1.0.0","1.2.0")
    var calls []string
    d.run=func(c *exec.Cmd)error{
        calls=append(calls,c.Args[1])
        if c.Args[1]=="link"{if _,err:=os.Stat(fresh);!os.IsNotExist(err){t.Fatal("new keg still selected")}}
        return nil
    }
    d.output=func(c *exec.Cmd)([]byte,error){
        if c.Args[1]=="--prefix"{return []byte(dir),nil}
        return []byte("Janus Confidential CLI version 1.0.0 (2026-12-24)\nhttps://github.com/leo1394/homebrew-janus\n"),nil
    }
    cause:=errors.New("activation failed")
    err:=rollbackBrew(d,target{brew:"/brew",formula:"leo1394/tap/janus",keg:old},"1.2.0",cause)
    if !errors.Is(err,cause)||!strings.Contains(err.Error(),"restored Homebrew")||strings.Join(calls," ")!="unlink link"{t.Fatal(err,calls)}
    if _,err=os.Stat(old);err!=nil{t.Fatal(err)}
}
