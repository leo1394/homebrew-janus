package download

import (
    "context"
    "crypto/sha256"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"
)

var slotName=regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`)
var digestName=regexp.MustCompile(`^[a-f0-9]{64}$`)

func Archive(ctx context.Context,a Asset,stderr io.Writer)([]byte,error){
    ctx,cancel:=context.WithTimeout(ctx,30*time.Minute);defer cancel()
    root,err:=os.UserCacheDir();if err!=nil{return nil,err}
    t:=transfer{asset:a,exchange:runCurl,delay:time.Second,out:terminal(stderr)}
    return t.archive(ctx,root)
}

func privateDir(path string)error{
    if err:=os.Mkdir(path,0700);err!=nil&&!os.IsExist(err){return err}
    info,err:=os.Lstat(path);if err!=nil{return err}
    if !info.IsDir()||info.Mode().Perm()&0077!=0||info.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid()){
        return errors.New("unsafe Janus download cache directory")
    }
    return nil
}

func cacheFile(path string,flags int)(*os.File,error){
    f,err:=os.OpenFile(path,flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0600)
    if err!=nil{return nil,err}
    info,err:=f.Stat()
    if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Sys().(*syscall.Stat_t).Nlink!=1||info.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid()){
        f.Close();return nil,errors.New("unsafe Janus download cache file")
    }
    return f,nil
}

// Retain one verified archive per product/architecture. A partial download
// belongs to one digest and must never be resumed across different releases.
func(t *transfer)archive(ctx context.Context,root string)([]byte,error){
    a:=t.asset
    if !validURL(a.URL,false)||!slotName.MatchString(a.Slot)||!digestName.MatchString(a.SHA256)||a.Limit<=0||a.Limit>128<<20||a.Size<0||a.Size>a.Limit{
        return nil,errors.New("invalid release archive metadata")
    }
    if ctx.Err()!=nil{return nil,ctx.Err()}
    if err:=os.MkdirAll(root,0700);err!=nil{return nil,err}
    dir:=root
    for _,name:=range []string{"Janus","downloads",a.Slot}{
        dir=filepath.Join(dir,name)
        if err:=privateDir(dir);err!=nil{return nil,err}
    }
    lock,err:=cacheFile(filepath.Join(dir,"lock"),os.O_RDWR|os.O_CREATE);if err!=nil{return nil,err}
    defer lock.Close()
    if err=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{return nil,errors.New("cannot lock cache, check for another download")}
    final:=filepath.Join(dir,"archive.tar.gz")
    if f,e:=cacheFile(final,os.O_RDONLY);e==nil{
        data,e:=verified(f,a)
        f.Close()
        if e!=nil{return nil,e}
        if data!=nil{
            if t.out!=nil{fmt.Fprintln(t.out,"==> Using verified cache for",a.Label)}
            return data,nil
        }
    }else if !os.IsNotExist(e){return nil,e}
    partial:=filepath.Join(dir,a.SHA256+".part")
    entries,err:=os.ReadDir(dir);if err!=nil{return nil,err}
    for _,entry:=range entries{
        digest,ok:=strings.CutSuffix(entry.Name(),".part")
        if ok&&digest!=a.SHA256&&digestName.MatchString(digest)&&entry.Type().IsRegular(){_ = os.Remove(filepath.Join(dir,entry.Name()))}
    }
    f,err:=cacheFile(partial,os.O_RDWR|os.O_CREATE);if err!=nil{return nil,err}
    defer f.Close()
    t.file=f
    size,err:=f.Seek(0,io.SeekEnd);if err!=nil{return nil,err}
    if size>0&&(a.Size==0||size>=a.Size){
        data,e:=verified(f,a);if e!=nil{return nil,e}
        if data!=nil{return data,os.Rename(partial,final)}
        if size>=a.Limit||a.Size>0{if err=f.Truncate(0);err!=nil{return nil,err}}
    }
    if err=t.run(ctx);err!=nil{return nil,err}
    if t.out!=nil{fmt.Fprintln(t.out,"==> Verifying SHA-256")}
    data,err:=verified(f,a);if err!=nil{return nil,err}
    if data==nil{
        _ = os.Remove(partial)
        return nil,errors.New("release archive SHA-256 mismatch")
    }
    if err=f.Sync();err!=nil{return nil,err}
    if err=ctx.Err();err!=nil{return nil,err}
    if err=os.Rename(partial,final);err!=nil{return nil,err}
    return data,nil
}

func verified(f *os.File,a Asset)([]byte,error){
    info,err:=f.Stat();if err!=nil{return nil,err}
    if info.Size()==0||info.Size()>a.Limit||a.Size>0&&info.Size()!=a.Size{return nil,nil}
    data,err:=io.ReadAll(io.NewSectionReader(f,0,info.Size()));if err!=nil{return nil,err}
    if int64(len(data))!=info.Size()||fmt.Sprintf("%x",sha256.Sum256(data))!=a.SHA256{return nil,nil}
    return data,nil
}
