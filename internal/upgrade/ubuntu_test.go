//go:build linux || darwin

package upgrade

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "crypto/sha256"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestUbuntuHostRollback(t *testing.T){
    if _,err:=ubuntuTarget("/tmp/janus");err==nil{t.Fatal("accepted unmanaged CLI")}
    for _,problem:=range []string{"","missing","restart","restore"}{t.Run(problem,func(t *testing.T){
        root,payload:=t.TempDir(),t.TempDir()
        paths:=[]string{filepath.Join(root,"janus-approval-core"),filepath.Join(root,"janus")}
        check:=func(want string){
            t.Helper()
            for _,p:=range paths{
                b,err:=os.ReadFile(p);if err!=nil||string(b)!=want+filepath.Base(p){t.Fatal(p,err,string(b))}
            }
        }
        for _,p:=range paths{
            name:=filepath.Base(p)
            if err:=os.WriteFile(p,[]byte("old "+name),0755);err!=nil{t.Fatal(err)}
            if problem=="missing"&&name=="janus"{continue}
            if err:=os.WriteFile(filepath.Join(payload,name),[]byte("new "+name),0700);err!=nil{t.Fatal(err)}
        }
        recovery:=0
        err:=replaceHost(payload,paths,func()error{
            check("new ")
            if problem!=""{return errors.New("failed restart")}
            return nil
        },func()error{
            recovery++
            check("old ")
            if problem=="restore"{return errors.New("recovery failed")}
            return nil
        })
        if problem==""{
            if err!=nil{t.Fatal(err)}
            check("new ")
        }else{
            if err==nil{t.Fatal("expected failure")}
            if problem=="restore"&&!strings.Contains(err.Error(),"recovery failed"){t.Fatal(err)}
            check("old ")
        }
        if (problem=="restart"||problem=="restore")!=(recovery==1){t.Fatal(recovery)}
        entries,e:=os.ReadDir(root);if e!=nil||len(entries)!=2{t.Fatal("staging not cleaned",e,entries)}
    })}
}

func TestUbuntuBundle(t *testing.T){
    for _,bad:=range []string{"","missing","corrupt","extra"}{
        var buf bytes.Buffer
        z:=gzip.NewWriter(&buf);w:=tar.NewWriter(z)
        add:=func(name,body string){
            if err:=w.WriteHeader(&tar.Header{Name:name,Typeflag:tar.TypeReg,Size:int64(len(body))});err!=nil{t.Fatal(err)}
            if _,err:=w.Write([]byte(body));err!=nil{t.Fatal(err)}
        }
        sums:=""
        for _,name:=range []string{"janus","janus-approval","janus-approval-core","janus-approval.service","janus-approval-core.service","janus-approval.socket","install.sh"}{
            if bad=="missing"&&name=="janus-approval-core"{continue}
            sums+=fmt.Sprintf("%x  %s\n",sha256.Sum256([]byte(name)),name)
            body:=name
            if bad=="corrupt"&&name=="janus"{body="changed"}
            add(name,body)
        }
        if bad=="extra"{add("../other","unexpected")}
        add("checksums",sums)
        if err:=w.Close();err!=nil{t.Fatal(err)}
        if err:=z.Close();err!=nil{t.Fatal(err)}
        if err:=unpackUbuntu(buf.Bytes(),t.TempDir());(err==nil)!=(bad==""){t.Fatal(bad,err)}
    }
}

func TestPublishedUbuntuBundles(t *testing.T){
    dir:=os.Getenv("JANUS_TEST_UBUNTU_RELEASE")
    if dir==""{t.Skip("requires a directory containing both published Ubuntu archives")}
    for _,arch:=range []string{"arm64","x86_64"}{
        files,err:=filepath.Glob(filepath.Join(dir,"janus_*_linux_"+arch+".tar.gz"))
        if err!=nil||len(files)!=1{t.Fatal(arch,err)}
        archive,err:=os.ReadFile(files[0]);if err!=nil{t.Fatal(err)}
        if err=unpackUbuntu(archive,t.TempDir());err!=nil{t.Fatal(arch,err)}
    }
}
