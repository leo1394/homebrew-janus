package mobilesqlite

import (
    "context"
    "crypto/rand"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type Table struct{
    Name string `json:"name"`
    Columns []string `json:"columns"`
    Indexes []string `json:"indexes"`
}
type Target struct{
    ID string `json:"id"`
    Mobile string `json:"mobileId"`
    Device string `json:"device"`
    Platform string `json:"platform"`
    User string `json:"user,omitempty"`
    App string `json:"app"`
    Database string `json:"database"`
    Name string `json:"name"`
    DisplayName string `json:"displayName,omitempty"`
    Identity string `json:"identity"`
    Provider string `json:"provider"`
    Mode string `json:"mode"`
    Locked bool `json:"readonly"`
    Capabilities []string `json:"capabilities"`
    Version string `json:"userVersion"`
    Tables []Table `json:"tables"`
    Partial bool `json:"partial"`
    Captured *time.Time `json:"captured,omitempty"`
    Observed time.Time `json:"observed"`
    Epoch uint64 `json:"epoch"`
}

func (t Target) Profile()janus.Profile{
    name:=t.DisplayName
    if name==""{name=t.Name+" · "+t.App+" · "+t.Device}
    return janus.Profile{ID:t.ID,Name:name,Platform:"database",Type:"sqlite"}
}

var targetID=regexp.MustCompile("^database:[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var invalid=errors.New("invalid SQLite registry")
func registry(s store.Store,change func(*[]Target)error)([]Target,error){
    dir:=filepath.Join(s.Root,"sqlite")
    if _,err:=os.Lstat(dir);os.IsNotExist(err)&&change==nil{return nil,nil}
    if err:=store.SecureDir(s.Root);err!=nil{return nil,err}
    unlock,err:=(store.Store{Root:dir}).Lock("targets");if err!=nil{return nil,err};defer unlock()
    path:=filepath.Join(dir,"targets.json")
    rows:=[]Target{}
    f,err:=os.OpenFile(path,os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if err==nil{
        defer f.Close()
        st,err:=f.Stat()
        if err!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid())||st.Size()>4<<20{return nil,invalid}
        data,err:=io.ReadAll(f);if err!=nil||json.Unmarshal(data,&rows)!=nil{return nil,invalid}
        seen:=map[string]bool{}
        for _,t:=range rows{
            if t.DisplayName!=""&&(store.ValidateDeviceName(t.DisplayName)!=nil||mobile.Safe(t.DisplayName)!=t.DisplayName){return nil,invalid}
            if !targetID.MatchString(t.ID)||seen[t.ID]||!packageID.MatchString(t.App)||!safeID.MatchString(t.Database)||
                !safeID.MatchString(t.Name)||t.Device!=mobile.Safe(t.Device)||t.Identity==""{return nil,invalid}
            seen[t.ID]=true
        }
    }else if !os.IsNotExist(err){return nil,err}
    if change==nil{return rows,nil}
    if err=change(&rows);err!=nil{return nil,err}
    data,err:=json.Marshal(rows);if err!=nil||len(data)>4<<20{return nil,invalid}
    tmp,err:=os.CreateTemp(dir,".targets-");if err!=nil{return nil,err}
    defer os.Remove(tmp.Name())
    if _,err=tmp.Write(data);err==nil{err=tmp.Sync()}
    closeErr:=tmp.Close();if err!=nil{return nil,err};if closeErr!=nil{return nil,closeErr}
    if err=os.Rename(tmp.Name(),path);err!=nil{return nil,err}
    parent,err:=os.Open(dir);if err!=nil{return nil,err};defer parent.Close()
    return rows,parent.Sync()
}

func List(s store.Store)([]Target,error){return registry(s,nil)}
func Get(s store.Store,id string)(Target,error){
    rows,err:=List(s);if err!=nil{return Target{},err}
    for _,row:=range rows{if row.ID==id{return row,nil}}
    return Target{},changed
}
func Rename(s store.Store,id,name string)error{
    if store.ValidateDeviceName(name)!=nil||mobile.Safe(name)!=name{return errors.New("invalid device name")}
    _,err:=registry(s,func(rows *[]Target)error{
        index:=-1
        for i,t:=range *rows{
            if t.ID==id{index=i;continue}
            if strings.EqualFold(t.Profile().Name,name){return fmt.Errorf("device name already exists: %s",name)}
        }
        if index<0{return changed}
        (*rows)[index].DisplayName=name
        return nil
    })
    return err
}
func Revoke(s store.Store,id string,remove bool)error{
    _,err:=registry(s,func(rows *[]Target)error{
        for i,t:=range *rows{
            if t.ID!=id{continue}
            if remove{*rows=append((*rows)[:i],(*rows)[i+1:]...)}else{(*rows)[i].Epoch++}
            return nil
        }
        return changed
    })
    return err
}

func Save(s store.Store,t *Target)error{
    _,err:=registry(s,func(rows *[]Target)error{
        for i,x:=range *rows{
            if x.Mobile==t.Mobile&&x.Platform==t.Platform&&x.User==t.User&&x.App==t.App&&x.Database==t.Database{
                if t.ID!=""&&(x.ID!=t.ID||x.Epoch!=t.Epoch||x.Identity!=t.Identity){return changed}
                // A refresh can come from a session opened before a rename.
                t.ID=x.ID;t.Epoch=x.Epoch;t.DisplayName=x.DisplayName
                if x.Identity!=t.Identity{t.Epoch++}
                (*rows)[i]=*t;return nil
            }
        }
        if t.ID!=""{return changed}
        var b [16]byte
        if _,err:=rand.Read(b[:]);err!=nil{return err}
        b[6]=b[6]&15|64;b[8]=b[8]&63|128
        t.ID=fmt.Sprintf("database:%x-%x-%x-%x-%x",b[:4],b[4:6],b[6:8],b[8:10],b[10:])
        *rows=append(*rows,*t);return nil
    })
    return err
}

func Quote(v string)string{return "'"+strings.ReplaceAll(v,"'","''")+"'"}

// Cache names only. Do not persist rows, default values, or schema SQL.
func (s *Session) ProfileSchema(ctx context.Context)error{
    r,err:=s.Query(ctx,"PRAGMA user_version")
    if err!=nil{return err}
    if len(r.Rows)!=1||len(r.Rows[0])!=1{return protocol}
    version:=r.Rows[0][0].Value
    r,err=s.Query(ctx,"SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 33")
    if err!=nil{return err}
    var tables []Table
    partial:=len(r.Rows)>32||r.Truncated
    for _,row:=range r.Rows{
        if len(row)!=1{return protocol}
        if len(tables)>=32{break}
        name:=row[0].Value
        if len(name)>256||mobile.Safe(name)!=name{partial=true;continue}
        t:=Table{Name:name}
        for _,meta:=range []struct{op string;dest *[]string}{{"table_info",&t.Columns},{"index_list",&t.Indexes}}{
            q,err:=s.Query(ctx,"PRAGMA "+meta.op+"("+Quote(name)+")")
            if err!=nil{if Fatal(err){return err};partial=true;continue}
            if q.Truncated{partial=true}
            for _,field:=range q.Rows{
                if len(field)<2{return protocol}
                if len(field[1].Value)>256{partial=true;continue}
                *meta.dest=append(*meta.dest,mobile.Safe(field[1].Value))
            }
        }
        tables=append(tables,t)
    }
    s.Capabilities=[]string{"readSql","schema","refresh",s.Provider}
    if s.WriteAllowed(){s.Capabilities=append(s.Capabilities,"requestWrite")}
    s.Tables=tables;s.Partial=partial;s.Version=version;s.Observed=time.Now().UTC()
    return nil
}
