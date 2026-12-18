package mobileapi

import (
    "crypto/sha1"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "unicode"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Project only routing fields from the legacy, atomically replaced records.
// Never write these files or cache a second, potentially stale registry.
type Phone struct{ID,Name,Platform,Medium string}
var invalid=errors.New("invalid mobile device index")
var targetID=regexp.MustCompile("^database:[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func readIndex(root,dir,file string,max int64,v any)error{
    path:=filepath.Join(root,dir)
    st,err:=os.Lstat(path);if os.IsNotExist(err){return nil}
    base,e:=os.Lstat(root)
    if e!=nil||!base.IsDir()||base.Mode().Perm()&0022!=0||base.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return invalid}
    if err!=nil||!st.IsDir()||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return invalid}
    f,err:=os.OpenFile(filepath.Join(path,file),os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if os.IsNotExist(err){return nil};if err!=nil{return invalid};defer f.Close()
    st,err=f.Stat()
    if err!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid())||st.Size()>max{return invalid}
    data,err:=io.ReadAll(io.LimitReader(f,max+1))
    if err!=nil||int64(len(data))>max||json.Unmarshal(data,v)!=nil{return invalid}
    return nil
}

func unsafeText(s string)bool{
    return strings.IndexFunc(s,func(r rune)bool{return unicode.IsControl(r)||unicode.In(r,unicode.Cf)})>=0
}
func Phones(root string)([]Phone,error){
    var doc *struct{Version int;Entries []Phone}
    if err:=readIndex(root,"mobile","history.json",1<<20,&doc);err!=nil{return nil,err}
    if doc==nil{return nil,nil}
    if doc.Version!=1||len(doc.Entries)>128{return nil,invalid}
    for _,p:=range doc.Entries{
        if p.ID==""||len(p.ID)>256||p.Platform!="ios"&&p.Platform!="android"||unsafeText(p.ID+p.Name+p.Medium){return nil,invalid}
    }
    return doc.Entries,nil
}
func Databases(root string)([]janus.Profile,error){
    var rows []struct{ID,Name,DisplayName,App,Device string}
    if err:=readIndex(root,"sqlite","targets.json",4<<20,&rows);err!=nil{return nil,err}
    var result []janus.Profile
    for _,t:=range rows{
        name:=t.DisplayName
        if name==""{name=t.Name+" · "+t.App+" · "+t.Device}
        if !targetID.MatchString(t.ID)||unsafeText(name){return nil,invalid}
        result=append(result,janus.Profile{ID:t.ID,Name:name,Platform:"database",Type:"sqlite"})
    }
    return result,nil
}

// DisplayID is a deterministic UUIDv5; protocol identifiers remain internal.
func DisplayID(key string)string{
    namespace:=[]byte{0x6b,0xa7,0xb8,0x11,0x9d,0xad,0x11,0xd1,0x80,0xb4,0x00,0xc0,0x4f,0xd4,0x30,0xc8}
    hash:=sha1.New();hash.Write(namespace);hash.Write([]byte("janus:mobile:"+key));id:=hash.Sum(nil)[:16];id[6]=(id[6]&0x0f)|0x50;id[8]=(id[8]&0x3f)|0x80
    return fmt.Sprintf("%x-%x-%x-%x-%x",id[:4],id[4:6],id[6:8],id[8:10],id[10:])
}
