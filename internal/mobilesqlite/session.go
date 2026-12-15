package mobilesqlite

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "regexp"
    "sort"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

var packageID=regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_-]*(\\.[A-Za-z0-9_][A-Za-z0-9_-]*)+$")
var digestPattern=regexp.MustCompile("^[a-f0-9]{64}$")
var safeID=regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$")

type Entry struct{
    engine.Candidate
    Live bool `json:"live"`
    Native string `json:"native,omitempty"`
    NativeWrite bool `json:"nativeWrite,omitempty"`
    native *engine.Candidate
}
type manifest struct{
    Version int
    App,Generation string
    Databases []Entry
}
type Session struct{
    Target
    Entries []Entry
    Active Entry
    runtime *mobile.Runtime
    device mobile.Device
    tool,uri,generation string
    approve func(string)bool
    worker *native
    bridge *bridge
    copy *snapshot
    writable bool
    shutdown func()
}

func Inspect(ctx context.Context,r *mobile.Runtime,d mobile.Device,approve func(string)bool)(*Session,[]string,error){
    t:=d.Preferred()
    if t.State=="unauthorized"{return nil,nil,errors.New("DEVICE_UNAUTHORIZED")}
    if !t.Verified||t.State!="available"{return nil,nil,errors.New("DEVICE_OFFLINE")}
    s:=&Session{runtime:r,device:d,approve:approve}
    s.Mobile=d.DisplayID();s.Device=d.Name;s.Platform=d.Platform
    ctx,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    var apps []string
    if d.Platform=="android"{
        tool,err:=r.Tool("adb");if err!=nil{return nil,nil,err};s.tool=tool
        user,err:=s.adb(ctx,"shell","am","get-current-user");if err!=nil{return nil,nil,lost}
        s.User=strings.TrimSpace(string(user))
        if _,err=strconv.ParseUint(s.User,10,32);err!=nil{return nil,nil,protocol}
        data,err:=s.adb(ctx,"shell","pm","list","packages","--user",s.User,"-3");if err!=nil{return nil,nil,lost}
        for _,row:=range strings.Fields(string(data)){
            if name,ok:=strings.CutPrefix(row,"package:");ok&&packageID.MatchString(name){apps=append(apps,name)}
        }
    }else if d.Platform=="ios"{
        data,err:=r.CoreJSON(ctx,"device","info","apps","--device",t.Target)
        if err!=nil{return nil,nil,lost}
        var info struct{Result struct{Apps []struct{BundleIdentifier string;BuiltByDeveloper,ContainerAccessible bool}}}
        if json.Unmarshal(data,&info)!=nil{return nil,nil,protocol}
        for _,app:=range info.Result.Apps{
            if app.BuiltByDeveloper&&app.ContainerAccessible&&packageID.MatchString(app.BundleIdentifier){apps=append(apps,app.BundleIdentifier)}
        }
    }else{return nil,nil,denied}
    sort.Strings(apps)
    return s,apps,nil
}

func (s *Session) verify(ctx context.Context)error{
    if s.Platform=="android"{
        data,err:=s.adb(ctx,"shell","getprop","ro.serialno")
        if err!=nil{return lost}
        if strings.TrimSpace(string(data))!=s.device.ID{return changed}
        data,err=s.adb(ctx,"shell","am","get-current-user")
        if err!=nil{return lost}
        if strings.TrimSpace(string(data))!=s.User{return changed}
    }
    return nil
}

func (s *Session) iosFile(ctx context.Context,name,path string)error{
    tool,err:=s.runtime.Tool("xcrun");if err!=nil{return err}
    _,err=s.runtime.Run(ctx,tool,"devicectl","device","copy","from","--device",s.device.ID,
        "--domain-type","appDataContainer","--domain-identifier",s.App,
        "--source","Documents/"+name,"--destination",path,"--timeout","10")
    if err!=nil{return errors.New("APP_EXPORT_UNAVAILABLE")}
    return nil
}

func (s *Session) readManifest(ctx context.Context)(manifest,error){
    var m manifest
    var data []byte
    var err error
    if s.Platform=="android"{
        // Only a known debug manifest may be read before database selection.
        script:="'p=app_flutter/janus-sqlite.json; test ! -L app_flutter && test ! -L $p || exit 1; if test -f $p; then head -c 65537 $p; else echo absent; fi'"
        data,err=s.adb(ctx,s.runAs("sh","-c",script)...)
        if err!=nil{return m,errors.New("APP_NOT_DEBUGGABLE or ACCESS_DENIED")}
        if strings.TrimSpace(string(data))=="absent"{return m,nil}
    }else{
        dir,err:=os.MkdirTemp("","janus-manifest-*");if err!=nil{return m,err};defer os.RemoveAll(dir)
        path:=filepath.Join(dir,"manifest")
        if err=s.iosFile(ctx,"janus-sqlite.json",path);err!=nil{return m,err}
        st,err:=os.Lstat(path);if err!=nil||!st.Mode().IsRegular()||st.Size()>65536{return m,protocol}
        data,err=os.ReadFile(path);if err!=nil{return m,protocol}
    }
    if len(data)>65536||json.Unmarshal(data,&m)!=nil||m.Version!=1||m.App!=s.App||len(m.Generation)<16||len(m.Databases)>256{return m,protocol}
    seen:=map[string]bool{}
    for _,e:=range m.Databases{
        if !safeID.MatchString(e.ID)||!safeID.MatchString(e.Name)||!digestPattern.MatchString(e.Identity)||seen[e.ID]||e.Native!=""&&!safeID.MatchString(e.Native){return m,protocol}
        seen[e.ID]=true
    }
    return m,nil
}

func (s *Session) Discover(ctx context.Context,app,mode,want string)error{
    if !packageID.MatchString(app){return denied}
    if mode!="auto"&&mode!="snapshot"&&mode!="live"{return errors.New("expected --mode auto, live or snapshot")}
    s.App=app;s.Mode=mode
    if err:=s.verify(ctx);err!=nil{return err}
    m,err:=s.readManifest(ctx);if err!=nil{return err}
    s.Entries=m.Databases;s.generation=m.Generation
    live:=false
    for _,e:=range m.Databases{if e.Live&&(want==""||want==e.ID||want==e.Name){live=true}}
    if live&&mode!="snapshot"{
        s.uri,err=relay(s.device.Preferred().Target,app)
        if err!=nil&&!(s.Platform=="ios"&&err==waiting){return err}
        if s.Platform=="ios"&&s.uri==""{s.uri,err=s.iosBridge(ctx);if err!=nil{return err}}
    }
    // An explicit registered id needs no Android deployment when the app
    // already supplies the requested channel. Never bypass an app restriction.
    for _,e:=range m.Databases{
        if (want==e.ID||want==e.Name&&e.Native==e.Name&&len(m.Databases)==1)&&(mode=="snapshot"&&e.Digest!=""||mode!="snapshot"&&e.Live&&s.uri!=""||!e.Live){return nil}
    }
    if s.Platform=="android"{
        n,err:=s.deploy(ctx)
        if err==unavailable&&len(m.Databases)>0{return nil}
        if err!=nil{return err}
        s.worker=n
        reply,err:=n.call(ctx,engine.Request{Op:"list"},nil);if err!=nil{return err}
        // The app process now holds the executable. Unlink it immediately
        // so a later USB disconnect cannot strand a helper on the phone.
        n.cleanup();n.cleanup=nil
        for _,item:=range reply.Files{
            linked:=false
            for i:=range s.Entries{
                e:=&s.Entries[i]
                if e.Native==item.Name{
                    if e.Live{e.native=&item}
                    linked=true
                }
            }
            if !linked{s.Entries=append(s.Entries,Entry{Candidate:item,native:&item})}
        }
    }
    if len(s.Entries)==0{return errors.New("NO_DATABASES: no eligible SQLite databases")}
    return nil
}

func (s *Session) Route(e Entry)string{
    if s.Mode!="snapshot"{
        if e.Live&&s.uri!=""{return "flutter"}
        if e.native!=nil{return "android"}
    }
    if s.Mode!="live"&&(e.native!=nil||e.Digest!=""){return "snapshot"}
    return ""
}

func (s *Session) Open(ctx context.Context,e Entry,previous *Target)error{
    s.Active=e;s.Database=e.ID;s.Name=e.Name;s.Identity=e.Identity
    s.Provider=s.Route(e)
    if previous!=nil{
        if s.Mobile!=previous.Mobile||s.Platform!=previous.Platform||s.App!=previous.App||s.User!=previous.User||
            e.ID!=previous.Database||e.Identity!=previous.Identity{return changed}
        s.ID=previous.ID;s.Epoch=previous.Epoch
    }
    if err:=s.verify(ctx);err!=nil{return err}
    if s.generation!=""{
        m,err:=s.readManifest(ctx);if err!=nil{return err}
        if m.Generation!=s.generation{return changed}
    }
    switch s.Provider{
    case "flutter":
        b,err:=openBridge(ctx,s.uri,s.App,s.generation,e.ID);if err!=nil{return err};s.bridge=b
    case "android":
    case "snapshot":
        if !s.approve(fmt.Sprintf("Copy a consistent, read-only snapshot of %s (estimated %d bytes, maximum 64 MiB) into a private temporary directory?",e.Name,e.Size)){return errors.New("APPROVAL_CANCELLED")}
        if err:=s.refreshCopy(ctx);err!=nil{return err}
    default:
        if s.Mode=="live"{return errors.New("LIVE_UNAVAILABLE: no live provider. No database copied")}
        return unavailable
    }
    return nil
}

func (s *Session) Close(){
    s.writable=false
    if s.bridge!=nil{s.bridge.close();s.bridge=nil}
    if s.shutdown!=nil{s.shutdown();s.shutdown=nil}
    if s.worker!=nil{s.worker.close();s.worker=nil}
    if s.copy!=nil{s.copy.close();s.copy=nil}
}

func (s *Session) Query(ctx context.Context,sql string)(engine.Result,error){
    ctx,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    var r engine.Result
    if len(sql)>engine.MaxSQL||strings.IndexByte(sql,0)>=0{return r,errors.New("SQL_NOT_ALLOWED")}
    if s.copy!=nil{
        result,err:=engine.Query(ctx,s.copy.db,sql,false)
        return result,remoteError(engine.Code(err))
    }
    if err:=s.verify(ctx);err!=nil{return r,err}
    if s.bridge!=nil{return s.bridge.call(ctx,"query",sql)}
    if s.worker==nil||s.Active.native==nil{return r,lost}
    if s.writable{
        if err:=s.checkGrant(ctx);err!=nil{s.ReadOnly();return r,err}
    }
    item:=s.Active.native
    reply,err:=s.worker.call(ctx,engine.Request{Op:"query",ID:item.ID,Identity:item.Identity,SQL:sql,Write:s.writable},nil)
    if s.writable&&(err==lost||err==protocol||err!=nil&&err.Error()=="SQLITE_IOERR"){return r,fmt.Errorf("WRITE_OUTCOME_UNKNOWN request %d on %s; verify before retrying",s.worker.seq,s.Name)}
    return reply.Result,err
}

func (s *Session) Refresh(ctx context.Context)error{
    if s.copy!=nil{return s.refreshCopy(ctx)}
    return nil
}

func Fatal(err error)bool{
    return err==changed||err==lost||err==protocol||err==denied||err!=nil&&(err.Error()=="SESSION_EXPIRED"||strings.HasPrefix(err.Error(),"WRITE_OUTCOME_UNKNOWN"))
}

