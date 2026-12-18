package cli

import (
    "context"
    "encoding/json"
    "fmt"
    "io"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Project the offline observations into an instance directory. Live state is
// supplied only on explicit refresh and is never written to the offline cache.
type databaseInstance struct{
    Engine string `json:"engine"`
    Host string `json:"host"`
    Port int `json:"port"`
    User string `json:"user"`
    TLSMode string `json:"tlsMode"`
    Version string `json:"version,omitempty"`
    CatalogStatus string `json:"catalogStatus"`
    Databases []databaseEntry `json:"databases"`
}
type databaseEntry struct{
    Name string `json:"name"`
    Access string `json:"access"`
    Limited bool `json:"limited"`
    Status string `json:"status"`
    Connected *bool `json:"connected,omitempty"`
}

func observationStatus(section deviceprofile.Section)string{
    if section.Status==""{return "not-collected"}
    if section.Status!="ok"{return section.Status}
    if time.Now().After(section.ExpiresAt){return "stale"}
    return "fresh"
}

func instanceProfile(p janus.Profile,snapshot deviceprofile.Snapshot,live map[string]bool)databaseInstance{
    mode:=database.ProfileTarget(p).ApprovalMode();if mode==""{mode="verify"}
    instance:=databaseInstance{Engine:p.Type,Host:p.Host,Port:p.Port,User:p.User,TLSMode:mode,Databases:[]databaseEntry{}}
    var names []string
    var overview struct{DatabaseAccess map[string]database.Access}
    catalog:=snapshot.Sections["overview"]
    if p.IsPostgreSQL(){
        catalog=snapshot.Sections[database.PostgresCatalogKey]
        var list database.PostgresCatalog
        if json.Unmarshal(catalog.Data,&list)==nil{names=list.Databases}
    }else{names,_=visibleDatabases(snapshot);_ = json.Unmarshal(catalog.Data,&overview)}
    instance.CatalogStatus=observationStatus(catalog)
    var latest time.Time
    for _,section:=range snapshot.Sections{
        if section.ObservedAt.Before(latest){continue}
        var data struct{Server database.Result}
        if json.Unmarshal(section.Data,&data)!=nil||len(data.Server.Rows)==0||len(data.Server.Rows[0])==0||data.Server.Rows[0][0]==nil{continue}
        instance.Version=*data.Server.Rows[0][0];latest=section.ObservedAt
    }
    for _,name:=range names{
        key:=database.ProfileKey(name,"")
        if p.IsPostgreSQL(){key=database.PostgresProfileKey(name,"","")}
        section:=snapshot.Sections[key]
        var data struct{Access database.Access}
        if json.Unmarshal(section.Data,&data)!=nil||data.Access.Mode==""{data.Access.Mode="unknown"}
        if access,ok:=overview.DatabaseAccess[name];ok&&!section.ObservedAt.After(catalog.ObservedAt){
            data.Access=access;section=catalog
        }
        entry:=databaseEntry{Name:name,Access:data.Access.Mode,Limited:data.Access.Limited,Status:observationStatus(section)}
        if live!=nil{connected:=live[name];entry.Connected=&connected}
        instance.Databases=append(instance.Databases,entry)
    }
    return instance
}

func liveDatabases(ctx context.Context,r database.Runtime,p janus.Profile,path string)map[string]bool{
    active:=map[string]bool{}
    if p.IsPostgreSQL(){
        names,err:=r.ActivePostgres(ctx,p);if err!=nil{return nil}
        for _,name:=range names{active[name]=true}
    }else{
        c,err:=database.Dial(ctx,path);if err!=nil{return nil};defer c.Close()
        reply,err:=c.Call(ctx,database.Request{Method:"list"})
        if err!=nil||!reply.Accepting||reply.DeviceID!=p.ID||reply.Binding!=database.Binding(p){return nil}
        for _,session:=range reply.Sessions{if session.Database!=""{active[session.Database]=true}}
    }
    return active
}

func printInstance(out io.Writer,instance databaseInstance)error{
    version:=instance.Version;if version==""{version="unknown"}
    fmt.Fprintf(out,"Endpoint: %s@%s:%d   TLS policy: %s   Version: %s\n",instance.User,instance.Host,instance.Port,instance.TLSMode,deviceprofile.SafeText(version))
    title:="MySQL · Databases";if instance.Engine=="postgresql"{title="PostgreSQL · Databases (CONNECT)"}
    fmt.Fprintf(out,"\n%s — %s\n",title,instance.CatalogStatus)
    result:=database.Result{Columns:[]string{"Database","Access","Observation","Connection"}}
    for _,entry:=range instance.Databases{
        access:=strings.ToUpper(entry.Access)
        if entry.Limited&&entry.Access!="unknown"{access+=" (limited)"}
        state:="—";if entry.Connected!=nil{state="Idle";if *entry.Connected{state="Active"}}
        result.Rows=append(result.Rows,[]*string{&entry.Name,&access,&entry.Status,&state})
    }
    return printPostgres(out,result,"table")
}
