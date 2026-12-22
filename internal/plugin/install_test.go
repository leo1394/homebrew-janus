//go:build darwin && !janus_no_plugins

package plugin

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "context"
    "crypto/sha256"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/spf13/cobra"
)

func TestRejectArchive(t *testing.T){
    for _,name:=range []string{"../escape","/bin/janus-mobile","bin/unexpected",mobileapi.Worker,"link"}{
        var buf bytes.Buffer
        z:=gzip.NewWriter(&buf);w:=tar.NewWriter(z)
        for _,n:=range []string{mobileapi.Worker,name,mobileapi.Executable}{
            h:=&tar.Header{Name:n,Size:1,Typeflag:tar.TypeReg}
            if n=="link"{h.Name=mobileapi.Executable;h.Typeflag=tar.TypeSymlink;h.Linkname="../escape";h.Size=0}
            if err:=w.WriteHeader(h);err!=nil{t.Fatal(err)}
            if h.Size>0{w.Write([]byte{0})}
        }
        w.Close();z.Close()
        if !errors.Is(unpack(t.TempDir(),buf.Bytes(),&version{}),invalid){t.Fatal("accepted",name)}
    }
}
func TestProtocolAndEnvironment(t *testing.T){
    t.Setenv("MYSQL_PWD","sample");t.Setenv("SSH_AUTH_SOCK","sample");t.Setenv("JANUS_TOKEN","sample")
    for _,env:=range environment(){if strings.Contains(env,"sample"){t.Fatal("secret forwarded")}}
    for _,raw:=range []string{`{}`,`{"jsonrpc":"2.0","id":"other","result":{}}`,`{"jsonrpc":"2.0","id":"a","error":{},"result":{}}`,strings.Repeat("x",mobileapi.MaxMessage+1)}{
        if _,e:=decodeResponse([]byte(raw),"a");!errors.Is(e,broken){t.Fatal("accepted invalid response")}
    }
}
func TestMissingNoNetwork(t *testing.T){
    if !supported(){t.Skip("unsupported host")}
    t.Setenv("HOME",t.TempDir());root,_:=storeRoot()
    m:=New(root);m.latest=func(context.Context)(asset,error){t.Fatal("implicit download");return asset{},nil}
    cmd:=&cobra.Command{};cmd.SetContext(context.Background());cmd.SetIn(strings.NewReader("y\n"))
    for _,method:=range mobileapi.Methods{
        if _,e:=m.Run(cmd,mobileapi.Call{Method:method,JSON:true});!errors.Is(e,missing){t.Fatal(method,e)}
    }
    if _,e:=os.Stat(root);!os.IsNotExist(e){t.Fatal("missing plugin created state")}
}

// Built by make package-mobile. Only this test substitutes local code signature
// verification for the production Developer ID and notarization policy.
func TestPackagedMobile(t *testing.T){
    archive:=os.Getenv("JANUS_TEST_MOBILE_ARCHIVE")
    if archive==""{t.Skip("set JANUS_TEST_MOBILE_ARCHIVE to a local test build")}
    data,err:=os.ReadFile(archive);if err!=nil{t.Fatal(err)}
    v:=strings.Split(filepath.Base(archive),"_")[1]
    a:=asset{Version:v,Size:len(data),Digest:fmt.Sprintf("%x",sha256.Sum256(data))}
    t.Setenv("HOME",t.TempDir());root,_:=storeRoot()
    m:=New(root)
    cmd:=&cobra.Command{};cmd.SetContext(context.Background())
    var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out)
    if core:=os.Getenv("JANUS_TEST_NOTARIZED_CORE");core!=""{
        // A test binary has no Developer ID. Use the actual release Core as
        // the team reference and exercise the complete production requirement.
        m.verify=func(path string)error{return verifyMobileSignature(core,path)}
        if e:=m.verify(core);!errors.Is(e,invalid){t.Fatal("accepted the Core as a mobile plugin")}
    }else{
        if e:=m.activate(cmd,a,data,false);!errors.Is(e,invalid){t.Fatal("accepted ad-hoc signature in production",e)}
        m.verify=func(path string)error{return exec.Command("/usr/bin/codesign","--verify","--strict",path).Run()}
    }
    if e:=m.activate(cmd,a,data,false);e!=nil{t.Fatal(e)}
    first,e:=m.read();if e!=nil||first.Current.Arch!=runtime.GOARCH{t.Fatal(e)}
    bad:=a;bad.Digest=strings.Repeat("a",64)
    if e=m.activate(cmd,bad,data,true);!errors.Is(e,invalid){t.Fatal("accepted bad digest",e)}
    bad=a;bad.Version="99.9.9"
    if e=m.activate(cmd,bad,data,true);!errors.Is(e,incompatible){t.Fatal("accepted mismatched signed version",e)}
    again,e:=m.read();if e!=nil||again!=first{t.Fatal("failed upgrade lost previous installation")}
    dir:=filepath.Join(root,"mobile");if e=os.Mkdir(dir,0700);e!=nil{t.Fatal(e)}
    record:=filepath.Join(dir,"history.json")
    if e=os.WriteFile(record,[]byte(`{"version":1,"entries":[{"platform":"ios","name":"Example","id":"test-device"}]}`),0600);e!=nil{t.Fatal(e)}
    id:=mobileapi.DisplayID("ios\x00test-device")
    if _,e=m.Run(cmd,mobileapi.Call{Method:"device.profile",ID:id,JSON:true});e!=nil||!strings.Contains(out.String(),`"udid":"test-device"`){t.Fatal("offline RPC",e,out.String())}
    lease,_,e:=m.acquire();if e!=nil{t.Fatal(e)};defer lease.Close()
    if e=m.activate(cmd,a,data,true);e!=nil{t.Fatal(e)}
    if e=m.manage(cmd,"rollback");e!=nil{t.Fatal(e)}
    rolled,e:=m.read();if e!=nil||rolled.Current!=first.Current{t.Fatal("rollback failed",e)}
    if e=m.manage(cmd,"remove");e!=nil{t.Fatal(e)}
    if _,e=m.read();!errors.Is(e,missing){t.Fatal(e)}
    for _,path:=range []string{record,lease.Name()}{if _,e=os.Stat(path);e!=nil{t.Fatal("lost history or active version",e)}}
    lease.Close()
    if e=m.activate(cmd,a,data,false);e!=nil{t.Fatal(e)}
    if _,e=os.Stat(lease.Name());!os.IsNotExist(e){t.Fatal("stale version retained")}
    s,_:=m.read()
    path:=filepath.Join(m.dir,s.Current.Directory,mobileapi.Worker)
    if e=os.WriteFile(path,[]byte("modified"),0600);e!=nil{t.Fatal(e)}
    if _,_,e=m.acquire();!errors.Is(e,invalid){t.Fatal("accepted modified worker",e)}
}

func TestMobileUpgradeDiscovery(t *testing.T){
    m:=New(filepath.Join(t.TempDir(),"base"))
    p:=m.mobileUpgrade()
    if v,e:=p.Installed();v!=""||e!=nil{t.Fatal(v,e)}
    if _,e:=os.Stat(m.root);!os.IsNotExist(e){t.Fatal("probe created plugin files")}
    if e:=os.MkdirAll(m.dir,0700);e!=nil{t.Fatal(e)}
    if e:=m.write(state{Current:version{Version:"0.4.2",Directory:"release-11"}});e!=nil{t.Fatal(e)}
    if v,e:=p.Installed();v!="0.4.2"||e!=nil{t.Fatal(v,e)}
    if e:=os.WriteFile(filepath.Join(m.dir,"current.json"),[]byte("invalid"),0600);e!=nil{t.Fatal(e)}
    if _,e:=p.Installed();e==nil{t.Fatal("malformed record treated as absent")}
}

func TestReleaseSelectionAndPrompt(t *testing.T){
    arch:=map[string]string{"arm64":"arm64","amd64":"x86_64"}[runtime.GOARCH]
    entry:=fmt.Sprintf(`{"name":"janus-mobile_1.0.0_darwin_%s.tar.gz","size":100,"digest":"sha256:%s"}`,arch,strings.Repeat("a",64))
    release:=func(items string)[]byte{return []byte(`{"tag_name":"v1.0.0","assets":[`+items+`]}`)}
    if _,e:=parseTarget(release(entry),"1.0.1");e==nil{t.Fatal("wrong Core target accepted")}
    a,e:=parseRelease(release(entry))
    if e!=nil||a.Version!="1.0.0"||!strings.HasSuffix(a.URL,"/v1.0.0/janus-mobile_1.0.0_darwin_"+arch+".tar.gz"){t.Fatal(a,e)}
    for _,items:=range []string{strings.Replace(entry,"1.0.0","1.0.1",1),entry+","+entry,strings.Replace(entry,"sha256:","",1),strings.Replace(entry,"darwin","linux",1),strings.Replace(entry,"1.0.0","../",1)}{
        if _,e=parseRelease(release(items));e==nil{t.Fatal("unsafe release accepted")}
    }
    m:=New(filepath.Join(t.TempDir(),"base"))
    cmd:=&cobra.Command{};cmd.SetContext(context.Background());cmd.SetIn(strings.NewReader("n\n"))
    var out bytes.Buffer;cmd.SetErr(&out)
    m.latest=func(context.Context)(asset,error){return a,nil}
    if e=m.install(cmd,false,true);!errors.Is(e,missing)||!strings.Contains(out.String(),"1.0.0"){t.Fatal("rejection",e)}
    m.latest=func(context.Context)(asset,error){return asset{},errors.New("offline")}
    if e=m.install(cmd,false,true);!errors.Is(e,missing){t.Fatal("offline",e)}
    if _,e=os.Stat(m.root);!os.IsNotExist(e){t.Fatal("attempt created state")}
}
