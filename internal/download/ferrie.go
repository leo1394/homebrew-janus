package download

import (
    "context"
    "fmt"
    "os"
    "path/filepath"
    "runtime"
    "time"
)

// Pin both the exact release URLs and checksums. A missing app installer
// must not trigger a Homebrew tap or change the user's PATH.
const ferrieBase="https://github.com/leo1394/homebrew-ferrie/releases/download/v0.2.8/ferrie_0.2.8_darwin_"

var ferrieDigests=map[string]string{
    "arm64":"565cbaee44bcc26e3110953b2bfe613357082d76df76a1d1ccf77cb1c83aaf52",
    "amd64":"e29aeaa2b257a551a0f8e41ddf52a7894c792dcd5b68c1e2b978ea17b77d148e",
}

func Ferrie(ctx context.Context)(string,error){
    digest,ok:=ferrieDigests[runtime.GOARCH]
    if runtime.GOOS!="darwin"||!ok{return "",fmt.Errorf("no bundled Ferrie release for %s/%s",runtime.GOOS,runtime.GOARCH)}
    root,err:=os.UserCacheDir();if err!=nil{return "",err}
    ctx,cancel:=context.WithTimeout(ctx,5*time.Minute);defer cancel()
    asset:=Asset{URL:ferrieBase+runtime.GOARCH,SHA256:digest,Limit:64<<20,Slot:"ferrie-"+runtime.GOARCH,Label:"Ferrie 0.2.8"}
    t:=transfer{asset:asset,exchange:runCurl,delay:time.Second,out:terminal(os.Stderr)}
    return t.ferrie(ctx,root)
}

func(t *transfer)ferrie(ctx context.Context,root string)(string,error){
    data,err:=t.archive(ctx,root);if err!=nil{return "",err}
    dir:=filepath.Join(root,"Janus","downloads",t.asset.Slot)
    path:=filepath.Join(dir,"ferrie")
    if f,e:=cacheFile(path,os.O_RDONLY);e==nil{
        cached,checkErr:=verified(f,t.asset)
        info,statErr:=f.Stat()
        f.Close()
        if checkErr==nil&&cached!=nil&&statErr==nil&&info.Mode().Perm()==0700{return path,nil}
    }else if !os.IsNotExist(e){return "",e}
    tmp,err:=os.CreateTemp(dir,".ferrie-");if err!=nil{return "",err}
    defer os.Remove(tmp.Name())
    if _,err=tmp.Write(data);err==nil{err=tmp.Chmod(0700)}
    if closeErr:=tmp.Close();err==nil{err=closeErr}
    if err!=nil{return "",err}
    if err=os.Rename(tmp.Name(),path);err!=nil{return "",err}
    return path,nil
}
