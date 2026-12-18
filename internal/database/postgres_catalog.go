package database

import (
    "context"
    "database/sql"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "time"

    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

const PostgresCatalogKey="postgresql:databases"
const catalogSource="postgresql.pg_database"
const catalogSQL="SELECT datname FROM pg_catalog.pg_database WHERE datallowconn AND pg_catalog.has_database_privilege(current_user, datname, 'CONNECT') ORDER BY datname"
const catalogFailure="Cannot refresh the PostgreSQL database list. Specify a known database with -d NAME."

type PostgresCatalog struct{
    Databases []string `json:"databases"`
    Via string `json:"via"`
}

func postgresCatalog(ctx context.Context,db *sql.DB,via string)deviceprofile.Section{
    started:=time.Now().UTC()
    request,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    rows,err:=db.QueryContext(request,catalogSQL)
    if err!=nil{return deviceprofile.Failure(catalogSource,catalogFailure)}
    defer rows.Close()
    list:=PostgresCatalog{Databases:[]string{},Via:via}
    size:=0
    for rows.Next(){
        var name string
        if rows.Scan(&name)!=nil||name==""||len(name)>63||deviceprofile.SafeText(name)!=name{return deviceprofile.Failure(catalogSource,catalogFailure)}
        size+=len(name)+4
        if size>deviceprofile.MaxSize/2{return deviceprofile.Failure(catalogSource,"PostgreSQL database list exceeds the profile limit. Use -d NAME.")}
        list.Databases=append(list.Databases,name)
    }
    if rows.Err()!=nil{return deviceprofile.Failure(catalogSource,catalogFailure)}
    section:=deviceprofile.Observation(catalogSource,"ok",list,15*time.Minute)
    section.AttemptedAt=started
    return section
}

func(s *Sessions)postgresCatalog(ctx context.Context)deviceprofile.Section{
    authorized:=func()bool{return s.profile.IsPostgreSQL()&&s.Accepting()&&(s.admit==nil||s.admit()==nil)&&(s.authorize==nil||s.authorize()==nil)}
    if !authorized(){return deviceprofile.Failure(catalogSource,catalogFailure)}
    result:=postgresCatalog(ctx,s.db,s.profile.Database)
    if !authorized(){return deviceprofile.Failure(catalogSource,catalogFailure)}
    return result
}

func(r Runtime)saveCatalog(p janus.Profile,section deviceprofile.Section)([]string,error){
    if err:=deviceprofile.Merge(r.Store,p,map[string]deviceprofile.Section{PostgresCatalogKey:section});err!=nil{return nil,err}
    var list PostgresCatalog
    if section.Status!="ok"||json.Unmarshal(section.Data,&list)!=nil||list.Via!=p.Database{return nil,errors.New(catalogFailure)}
    return list.Databases,nil
}

func(r Runtime)RefreshPostgresCatalog(ctx context.Context,p janus.Profile,path string)([]string,error){
    if !p.IsPostgreSQL(){return nil,errors.New("expected PostgreSQL device")}
    c,err:=Dial(ctx,path)
    if err==nil{
        defer c.Close()
        reply,err:=c.Call(ctx,Request{Method:"postgres-databases"})
        if err==nil&&reply.DeviceID==p.ID&&reply.Binding==Binding(p)&&reply.Profile!=nil&&reply.Profile.Source==catalogSource{
            return r.saveCatalog(p,*reply.Profile)
        }
    }
    return r.saveCatalog(p,deviceprofile.Failure(catalogSource,catalogFailure))
}

// The cache can supply a way into a restricted cluster. It never supplies
// choices or determines whether the picker can be skipped.
func(r Runtime)PostgresEntry(p janus.Profile)string{
    snapshot,err:=deviceprofile.Read(r.Store,p)
    var list PostgresCatalog
    if err==nil&&json.Unmarshal(snapshot.Sections[PostgresCatalogKey].Data,&list)==nil{
        for _,name:=range list.Databases{if name==list.Via&&name!=""&&len(name)<=63&&deviceprofile.SafeText(name)==name{return name}}
    }
    return ""
}

type PostgresPicker func(context.Context,[]string)(int,error)

func(r Runtime)SelectPostgres(ctx context.Context,p *janus.Profile,pick PostgresPicker)(string,error){
    if !p.IsPostgreSQL()||p.Database!=""||pick==nil{return "",errors.New("invalid PostgreSQL selection")}
    a,err:=r.Store.Account(p.AccountID);if err!=nil{return "",err}
    active,err:=r.ActivePostgres(ctx,*p);if err!=nil{return "",err}
    for _,via:=range active{
        source:=*p;source.Database=via
        path,err:=r.Find(ctx,source);if err!=nil{return "",err};if path==""{continue}
        names,err:=r.RefreshPostgresCatalog(ctx,source,path);if err!=nil{continue}
        index,err:=pick(ctx,names);if err!=nil{return "",err}
        if index<0||index>=len(names){return "",errors.New("invalid PostgreSQL selection")}
        p.Database=names[index]
        return r.Ensure(ctx,p,a,false,false)
    }
    if len(active)>0{return "",errors.New(catalogFailure)}
    p.Database=r.PostgresEntry(*p)
    if p.Database==""{p.Database=p.User}
    return r.ensure(ctx,p,a,false,false,true,pick)
}

// A cold connection uses the private startup pipe for the selection. No
// discoverable owner or agent access is created for the temporary database.
func(r Runtime)chooseBeforeServing(ctx context.Context,p janus.Profile,db *sql.DB,secret []byte,in io.Reader,out io.Writer,prompt trustPrompt)(*sql.DB,janus.Profile,error){
    names,err:=r.saveCatalog(p,postgresCatalog(ctx,db,p.Database))
    if err!=nil{return db,p,connectionFailure(catalogFailure)}
    encoded,err:=json.Marshal(names);if err!=nil{return db,p,err}
    if _,err=fmt.Fprintln(out,"databases "+string(encoded));err!=nil{return db,p,err}
    var index int
    if err=json.NewDecoder(io.LimitReader(in,32)).Decode(&index);err!=nil||index<0||index>=len(names){return db,p,errors.New("invalid PostgreSQL selection")}
    current,err:=r.Store.Get(p.ID)
    if err!=nil||current!=p.DeviceRecord(){return db,p,errors.New("PostgreSQL device changed during selection")}
    if names[index]==p.Database{return db,p,nil}
    db.Close()
    p.Database=names[index]
    db,selected,err:=openInteractive(ctx,p,secret,prompt)
    return db,selected,err
}
