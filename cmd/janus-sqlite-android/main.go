// janus-sqlite-android runs inside the selected debug application's run-as
// sandbox. Stdout carries one JSON frame per request, then exact backup bytes.
package main

import (
    "bufio"
    "context"
    "crypto/sha256"
    "encoding/json"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

var namePattern=regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")

func inspect(name string)(engine.Candidate,bool){
    var empty engine.Candidate
    if !namePattern.MatchString(name){return empty,false}
    path:=filepath.Join("databases",name)
    for _,suffix:=range []string{"-wal","-shm","-journal"}{
        if strings.HasSuffix(name,suffix){return empty,false}
        if s,err:=os.Lstat(path+suffix);err==nil&&!s.Mode().IsRegular()||err!=nil&&!os.IsNotExist(err){return empty,false}
    }
    dir,err:=os.Lstat("databases");if err!=nil||!dir.IsDir(){return empty,false}
    file,err:=os.Lstat(path);if err!=nil||!file.Mode().IsRegular(){return empty,false}
    st:=file.Sys().(*syscall.Stat_t)
    if st.Uid!=uint32(os.Getuid())||st.Nlink!=1{return empty,false}
    f,err:=os.Open(path);if err!=nil{return empty,false};defer f.Close()
    var header [16]byte
    if _,err:=io.ReadFull(f,header[:]);err!=nil||string(header[:])!="SQLite format 3\x00"{return empty,false}
    key:=sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%d/%s",st.Uid,st.Dev,dir.Sys().(*syscall.Stat_t).Ino,st.Ino,name)))
    return engine.Candidate{ID:name,Name:name,Size:file.Size(),Identity:fmt.Sprintf("%x",key)},true
}

func handle(q engine.Request)(r engine.Reply,backup *os.File){
    r.Seq=q.Seq
    if q.Op=="list"{
        rows,err:=os.ReadDir("databases")
        if err!=nil&&!os.IsNotExist(err){r.Error="ACCESS_DENIED";return}
        for _,row:=range rows{
            if item,ok:=inspect(row.Name());ok{r.Files=append(r.Files,item)}
            if len(r.Files)>=256{break}
        }
        return
    }
    item,ok:=inspect(q.ID)
    if !ok||item.Identity!=q.Identity{r.Error="TARGET_CHANGED";return}
    c,err:=engine.Open(filepath.Join("databases",item.Name),q.Write&&q.Op=="query")
    if err!=nil{r.Error=engine.Code(err);return}
    defer c.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
    c.SetInterrupt(ctx)
    switch q.Op{
    case "query":
        r.Result,err=engine.Query(ctx,c,q.SQL,q.Write)
        r.Error=engine.Code(err)
    case "snapshot":
        if item.Size>engine.MaxSnapshot{r.Error="SNAPSHOT_TOO_LARGE";return}
        dir,err:=os.Lstat("cache")
        if err!=nil||!dir.IsDir(){r.Error="ACCESS_DENIED";return}
        f,err:=os.CreateTemp("cache",".janus-*");if err!=nil{r.Error="ACCESS_DENIED";return}
        defer os.Remove(f.Name())
        if err=c.Backup("main",f.Name());err!=nil{f.Close();r.Error=engine.Code(err);return}
        st,err:=f.Stat()
        if err!=nil||st.Size()<=0||st.Size()>engine.MaxSnapshot{f.Close();r.Error="SNAPSHOT_TOO_LARGE";return}
        r.Bytes=st.Size();backup=f
    default:r.Error="SQL_NOT_ALLOWED"
    }
    return
}

func main(){
    if os.Getuid()<10000||os.Getuid()!=os.Geteuid(){return}
    timer:=time.AfterFunc(engine.Idle,func(){os.Exit(1)})
    out:=json.NewEncoder(os.Stdout)
    scanner:=bufio.NewScanner(os.Stdin)
    scanner.Buffer(nil,engine.MaxSQL*6+4096)
    for seq:=1;scanner.Scan();seq++{
        var q engine.Request
        if json.Unmarshal(scanner.Bytes(),&q)!=nil||q.Seq!=seq{return}
        timer.Reset(engine.Idle)
        r,f:=handle(q)
        if out.Encode(r)!=nil{return}
        if f!=nil{
            _,err:=io.CopyN(os.Stdout,f,r.Bytes);f.Close()
            if err!=nil{return}
        }
    }
}
