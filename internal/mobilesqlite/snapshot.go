package mobilesqlite

import (
    "context"
    "crypto/sha256"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "syscall"
    "time"

    db "github.com/ncruces/go-sqlite3"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
    "github.com/leo1394/homebrew-janus/internal/store"
)

type snapshot struct{
    dir string
    db *db.Conn
    lock *os.File
}

func (p *snapshot) close(){
    if p.db!=nil{p.db.Close()}
    os.RemoveAll(p.dir)
    if p.lock!=nil{p.lock.Close()}
}

func tempCopy(root string)(*snapshot,error){
    if err:=store.SecureDir(root);err!=nil{return nil,err}
    dir:=filepath.Join(root,"sqlite")
    if err:=store.SecureDir(dir);err!=nil{return nil,err}
    lock,err:=(store.Store{Root:dir}).Lock("cleanup");if err!=nil{return nil,err};defer lock()
    stale,_:=filepath.Glob(filepath.Join(dir,"snapshot-*"))
    for _,name:=range stale{
        st,err:=os.Lstat(name);if err!=nil||!st.IsDir()||st.Mode().Perm()!=0700{continue}
        f,err:=os.Open(name);if err!=nil{continue}
        if syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)==nil{os.RemoveAll(name)}
        f.Close()
    }
    var fs syscall.Statfs_t
    if syscall.Statfs(dir,&fs)!=nil||uint64(fs.Bavail)*uint64(fs.Bsize)<engine.MaxSnapshot{return nil,errors.New("SNAPSHOT_INSUFFICIENT_SPACE")}
    path,err:=os.MkdirTemp(dir,"snapshot-");if err!=nil{return nil,err}
    p:=&snapshot{dir:path}
    if p.lock,err=os.Open(path);err==nil{err=syscall.Flock(int(p.lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)}
    if err!=nil{p.close();return nil,err}
    return p,nil
}

func (s *Session) refreshCopy(ctx context.Context)error{
    ctx,cancel:=context.WithTimeout(ctx,20*time.Second);defer cancel()
    if err:=s.verify(ctx);err!=nil{return err}
    p,err:=tempCopy(s.runtime.Root);if err!=nil{return err}
    defer func(){if s.copy!=p{p.close()}}()
    path:=filepath.Join(p.dir,"database.sqlite")
    created:=time.Now().UTC()
    if item:=s.Active.native;item!=nil{
        f,err:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if err!=nil{return err}
        _,err=s.worker.call(ctx,engine.Request{Op:"snapshot",ID:item.ID,Identity:item.Identity},f)
        closeErr:=f.Close()
        if err!=nil{return err};if closeErr!=nil{return closeErr}
    }else{
        m,err:=s.readManifest(ctx);if err!=nil{return err}
        var e Entry
        for _,candidate:=range m.Databases{if candidate.ID==s.Database{e=candidate}}
        if e.Identity!=s.Identity||len(e.Digest)!=64{return changed}
        if e.Size<=0||e.Size>engine.MaxSnapshot{return errors.New("SNAPSHOT_TOO_LARGE")}
        created,err=time.Parse(time.RFC3339Nano,e.Created);if err!=nil{return protocol}
        name:="janus-"+e.ID+".sqlite"
        if s.Platform=="ios"{
            if err=s.iosFile(ctx,name,path);err!=nil{return err}
        }else{
            f,err:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if err!=nil{return err}
            script:="'p=app_flutter/"+name+"; test ! -L app_flutter && test -f $p && test ! -L $p && head -c 67108865 $p'"
            cmd:=exec.CommandContext(ctx,s.tool,append([]string{"-s",s.device.Preferred().Target},s.runAs("sh","-c",script)...)...)
            cmd.Stdout=f;err=cmd.Run();f.Close()
            if err!=nil{return lost}
        }
        st,err:=os.Lstat(path)
        if err!=nil||!st.Mode().IsRegular()||st.Size()!=e.Size{return errors.New("SNAPSHOT_INCONSISTENT")}
        if err=os.Chmod(path,0600);err!=nil{return err}
        f,err:=os.Open(path);if err!=nil{return err}
        hash:=sha256.New();_,err=io.Copy(hash,f);f.Close()
        if err!=nil||fmt.Sprintf("%x",hash.Sum(nil))!=e.Digest{return errors.New("SNAPSHOT_INCONSISTENT")}
    }
    p.db,err=engine.OpenSnapshot(path)
    if err!=nil{return remoteError(engine.Code(err))}
    if engine.Check(ctx,p.db)!=nil{return errors.New("SNAPSHOT_INCONSISTENT")}
    old:=s.copy;s.copy=p;s.Captured=&created
    if old!=nil{old.close()}
    return nil
}
