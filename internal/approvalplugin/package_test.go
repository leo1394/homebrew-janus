//go:build (linux || darwin) && !janus_no_plugins

package approvalplugin

import (
    "context"
    "fmt"
    "os"
    "path/filepath"
    "runtime"
    "strings"
    "testing"
)

func TestServicePackageTrust(t *testing.T){
    arch:=map[string]string{"arm64":"arm64","amd64":"x86_64"}[runtime.GOARCH]
    name:="janus-approval_1.0.0_"+runtime.GOOS+"_"+arch
    asset:=fmt.Sprintf(`{"name":"%s","digest":"sha256:%s","size":456}`,name,strings.Repeat("a",64))
    releaseJSON:=func(a string)[]byte{return []byte(`{"tag_name":"v1.0.0","assets":[`+a+`]}`)}
    if a,r,e:=parseRelease(releaseJSON(asset));e!=nil||r.Version!="1.0.0"||!strings.HasSuffix(a.URL,"/"+name){t.Fatal("valid release",e)}
    for _,bad:=range []string{strings.Replace(asset,"1.0.0","1.0.1",1),asset+","+asset,strings.Replace(asset,"sha256","sha1",1),strings.Replace(asset,name,"../"+name,1),strings.Replace(asset,name,"janus-mobile",1)}{
        if _,_,e:=parseRelease(releaseJSON(bad));e==nil{t.Fatal("invalid release accepted")}
    }
    dir:=t.TempDir()
    target:=filepath.Join(dir,"candidate")
    if atomic(target,[]byte("fixture"),0700)!=nil{t.Fatal("staging")}
    if _,_,e:=fetch(context.Background(),target,nil);e==nil{t.Fatal("untrusted local path")}
    if os.Symlink(target,target+".link")!=nil{t.Fatal("symlink fixture")}
    if _,e:=regular(target+".link",false);e==nil{t.Fatal("symlink accepted")}
}
