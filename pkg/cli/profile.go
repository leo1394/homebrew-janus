package cli

import (
    "context"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "sort"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type sshProfileCollector interface{CollectProfile(context.Context,janus.Profile)error}
func postgresSection(key string)(string,string,bool){
    if !strings.HasPrefix(key,"postgresql:"){return "","",false}
    value:=strings.TrimPrefix(key,"postgresql:");i:=strings.LastIndexByte(value,':')
    if i<=0{return "","",false};return value[:i],value[i+1:],true
}
func addProfileCommands(root *cobra.Command,s store.Store,r janus.SSHRuntime,db database.Runtime,m mobileapi.Runner,complete func(*cobra.Command,[]string,string)([]string,cobra.ShellCompDirective)){
    var refresh,asJSON,showAll,onlyMobile bool;var databaseName,schema,table string
    command:=&cobra.Command{Use:"profile [ID|NAME]",Short:"View a cached device profile or explicitly refresh it.",Long:"Show locally cached SSH system information, agent capabilities, Android and iOS details, mobile SQLite schema or MySQL and PostgreSQL metadata. iOS profiles include the native UDID. Use --mobile to select only phones and their SQLite databases. Reading does not connect or request credentials. --refresh uses the normal connection approval when required. MySQL profiles show account grants and server read-only settings separately. Table details are collected on request without reading business rows.",Args:cobra.MaximumNArgs(1),Example:"  janus profile\n  janus profile --mobile\n  janus profile MOBILE_ID --json\n  janus profile server-name --refresh\n  janus profile database-name --database app --table orders --refresh\n  janus profile database-name --show-all --refresh\n  janus profile server-name --json",RunE:func(cmd *cobra.Command,args []string)error{
        if showAll&&(databaseName!=""||table!=""){return errors.New("--show-all cannot be combined with --database or --table")}
        if len(databaseName)>64||len(table)>64{return errors.New("database and table names must be at most 64 bytes")}
        rows,phones,err:=profileDevices(s,onlyMobile);if err!=nil{return err}
        var p janus.Profile
        if len(args)==0{
            if onlyMobile&&len(rows)==0{return errors.New("no cached mobile devices; run janus devices --mobile")}
            p,err=pickSavedDevice(cmd,rows,"Select device")
        }else{
            target:=args[0]
            if !onlyMobile{alias,e:=s.DatabaseAlias(target);if e!=nil{return e};if alias!=""{target=alias}}
            p,err=resolveProfile(rows,phones,target)
        }
        if err!=nil{return err}
        var active []string
        var live map[string]bool
        if p.IsPostgreSQL(){
            if showAll&&schema!=""{return errors.New("--show-all cannot be combined with --schema")}
            p.Database=databaseName
            if refresh&&p.Database==""{
                active,err=db.ActivePostgres(cmd.Context(),p);if err!=nil{return err}
                if len(active)>1&&(schema!=""||table!=""){return errors.New("multiple PostgreSQL databases connected; select one with --database")}
                if len(active)>0{p.Database=active[0]}else{p.Database=db.PostgresEntry(p)}
            }
            if table!=""&&schema==""{schema="public"}
            if schema!=""&&!database.PostgresIdentifier(schema)||table!=""&&!database.PostgresIdentifier(table){return errors.New("invalid PostgreSQL schema or table")}
        }else{
            if schema!=""{return errors.New("--schema requires a PostgreSQL device")}
            if table!=""&&databaseName==""{return errors.New("--table requires --database")}
            if (showAll||databaseName!=""||table!="")&&!p.IsMySQL(){return errors.New("database profile options require a MySQL device")}
        }
        if p.IsSQLite()||p.Platform=="android"||p.Platform=="ios"{
            return mobileapi.Do(cmd,m,mobileapi.Call{Method:"device.profile",ID:p.ID,Refresh:refresh,JSON:asJSON})
        }
        if refresh{
            switch{
            case p.IsNetworkDatabase():
                account,err:=s.Account(p.AccountID);if err!=nil{return err};path,err:=db.Ensure(cmd.Context(),&p,account,false,false);if err!=nil{return reportMySQLStartup(cmd,err)}
                if p.IsPostgreSQL(){
                    if _,err:=db.RefreshPostgresCatalog(cmd.Context(),p,path);err!=nil{return err}
                }
                if err:=db.RefreshProfile(cmd.Context(),p,path,databaseName,table,schema);err!=nil{return err}
                if showAll&&p.IsMySQL(){if err:=refreshAllDatabases(cmd.Context(),s,db,p,path);err!=nil{return err}}
                if p.IsPostgreSQL()&&len(active)>1{
                    // Only reuse existing owners. Never open other databases to infer grants.
                    for _,name:=range active[1:]{
                        other:=p;other.Database=name
                        socket,err:=db.Find(cmd.Context(),other);if err!=nil{return err};if socket==""{continue}
                        if err=db.RefreshProfile(cmd.Context(),other,socket,name,"");err!=nil{return err}
                    }
                }
                if databaseName==""&&schema==""{live=liveDatabases(cmd.Context(),db,p,path)}
            case p.IsAgent():
                p,err=refreshAgentProfile(cmd.Context(),s,r,p);if err!=nil{return err}
            default:
                collector,ok:=r.(sshProfileCollector);if !ok{return errors.New("runtime does not support SSH profiles")}
                if err:=r.Ensure(cmd.Context(),p);err!=nil{return err};if err:=collector.CollectProfile(cmd.Context(),p);err!=nil{return err}
            }
        }
        snapshot,err:=deviceprofile.Read(s,p);if os.IsNotExist(err){return errors.New("no cached profile; connect to the device or run janus profile ID --refresh")};if err!=nil{return err}
        if p.IsPostgreSQL()&&p.Database==""&&schema!=""{
            for key:=range snapshot.Sections{
                db,_,ok:=postgresSection(key);if !ok||key!=database.PostgresProfileKey(db,schema,table){continue}
                if p.Database!=""&&p.Database!=db{return errors.New("multiple cached PostgreSQL databases; select one with --database")}
                p.Database=db
            }
        }
        if databaseName!=""||schema!=""{key:=database.ProfileKey(databaseName,table);if p.IsPostgreSQL(){key=database.PostgresProfileKey(p.Database,schema,table)};section,ok:=snapshot.Sections[key];if !ok{return errors.New("metadata not cached; repeat with --refresh")};snapshot.Sections=map[string]deviceprofile.Section{key:section}}
        var instance *databaseInstance
        if p.IsNetworkDatabase()&&databaseName==""&&schema==""{
            summary:=instanceProfile(p,snapshot,live);instance=&summary
        }
        if showAll&&p.IsMySQL(){snapshot,err=allDatabaseProfiles(snapshot);if err!=nil{return err}}
        if asJSON{
            return json.NewEncoder(cmd.OutOrStdout()).Encode(struct{
                deviceprofile.Snapshot
                Instance *databaseInstance `json:"instance,omitempty"`
            }{snapshot,instance})
        }
        fmt.Fprintf(cmd.OutOrStdout(),"%s (%s/%s)\nCached observations only; not an access grant.\n",deviceprofile.SafeText(snapshot.Name),snapshot.Platform,snapshot.Type)
        if instance!=nil{if err:=printInstance(cmd.OutOrStdout(),*instance);err!=nil{return err}}
        keys:=[]string{};for key:=range snapshot.Sections{if !p.IsMySQL()||key!="overview"{keys=append(keys,key)}};sort.Strings(keys)
        if _,ok:=snapshot.Sections["overview"];p.IsMySQL()&&ok{keys=append([]string{"overview"},keys...)}
        if p.IsPostgreSQL()&&len(keys)>1{for i,key:=range keys{if key==database.PostgresCatalogKey{copy(keys[1:i+1],keys[:i]);keys[0]=key;break}}}
        for _,key:=range keys{
            section:=snapshot.Sections[key];freshness:="fresh";if section.Status=="failed"||time.Now().After(section.ExpiresAt){freshness="stale"}
            label:=key
            if p.IsMySQL()&&!showAll{label=mysqlSectionLabel(key)}
            if p.IsPostgreSQL(){
                if key==database.PostgresCatalogKey{label="Database list observation"}else if db,name,ok:=postgresSection(key);ok{label="PostgreSQL · "+db;if name!="*"{label+=" · "+name}}
            }
            fmt.Fprintf(cmd.OutOrStdout(),"\n%s — %s, %s\nSource: %s\nObserved: %s\n",deviceprofile.SafeText(label),section.Status,freshness,section.Source,section.ObservedAt.Format(time.RFC3339))
            if section.Error!=""{fmt.Fprintln(cmd.OutOrStdout(),deviceprofile.SafeText(section.Error))}
            if p.IsPostgreSQL()&&key==database.PostgresCatalogKey{
                continue
            }
            var value any
            if len(section.Data)==0||json.Unmarshal(section.Data,&value)!=nil{continue}
            if p.IsNetworkDatabase(){
                summary:=mysqlAccessSummary(section.Data)
                if p.IsPostgreSQL(){summary=strings.Replace(strings.Replace(summary,"MySQL","PostgreSQL",1),"Server read-only","Transaction read-only",1)}
                fmt.Fprintln(cmd.OutOrStdout(),summary)
                if fields,ok:=value.(map[string]any);ok{delete(fields,"access");if instance!=nil{delete(fields,"databases");delete(fields,"databaseAccess")}}
            }
            data,err:=json.MarshalIndent(value,"","  ");if err!=nil{return err}
            for _,line:=range strings.Split(string(data),"\n"){if _,err:=fmt.Fprintln(cmd.OutOrStdout(),deviceprofile.SafeText(line));err!=nil{return err}}
        }
        return nil
    }}
    command.ValidArgsFunction=complete
    command.Flags().BoolVar(&onlyMobile,"mobile",false,"Limit profiles to Android, iOS and mobile SQLite devices")
    command.Flags().BoolVar(&refresh,"refresh",false,"Collect through an authorized connection; prompt if required")
    command.Flags().BoolVar(&showAll,"show-all",false,"Show visible database profiles; refresh MySQL directories or already connected PostgreSQL databases")
    command.Flags().BoolVar(&asJSON,"json",false,"Print cached observations and timestamps as JSON")
    command.Flags().StringVarP(&databaseName,"database","d","","MySQL or PostgreSQL database")
    command.Flags().StringVar(&schema,"schema","","PostgreSQL schema (default public for --table)")
    command.Flags().StringVar(&table,"table","","Table whose metadata to inspect")
    root.AddCommand(command)
    root.AddCommand(&cobra.Command{Use:"__profile-ssh ID",Hidden:true,Args:cobra.ExactArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        p,err:=s.Get(args[0]);if err!=nil{return err};if p.IsAgent()||p.IsNetworkDatabase(){return errors.New("not an SSH device")}
        collector,ok:=r.(sshProfileCollector);if !ok{return errors.New("profile collector unavailable")};return collector.CollectProfile(cmd.Context(),p)
    }})
}
func refreshAgentProfile(ctx context.Context,s store.Store,r janus.SSHRuntime,p janus.Profile)(janus.Profile,error){
    transport,ok:=r.(agentTransport);if !ok{return p,errors.New("agent transport unavailable")}
    stream,err:=transport.Agenux(ctx,p);if err!=nil{return p,err};defer stream.Close()
    client,err:=a2x.New(stream,nil,nil);if err!=nil{return p,err};defer client.Close()
    if err:=authenticateAgent(ctx,client,r,p,p.InstanceName);err!=nil{return p,err}
    request,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel();var info deviceprofile.AgentInfo
    if err:=client.Call(request,"agent.info",struct{}{},&info);err!=nil{
        _ = deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"overview":deviceprofile.Failure("a2x.agent.info","agent profile discovery unavailable")})
        return p,errors.New("agent profile discovery unavailable; server must support agent.info")
    }
    p,err=s.RegisterAuthenticatedAgent(p,false,info.InstanceID,info.Type,"");if err!=nil{return p,err}
    return p,deviceprofile.Agent(s,p,info,client.Capabilities().Terminal)
}

func mysqlSectionLabel(key string)string{
    parts:=strings.Split(key,":")
    if !(len(parts)==2&&parts[0]=="database"||len(parts)==3&&parts[0]=="table"){return key}
    for i:=1;i<len(parts);i++{
        name,err:=hex.DecodeString(parts[i]);if err!=nil{return key}
        parts[i]=string(name)
    }
    return parts[0]+": "+strings.Join(parts[1:],".")
}

func mysqlAccessSummary(data json.RawMessage)string{
    var observation struct{Access database.Access}
    if json.Unmarshal(data,&observation)!=nil||observation.Access.Mode==""{return "MySQL data access: UNKNOWN (run janus profile ID --refresh)"}
    a:=observation.Access
    summary:="MySQL data access: "+strings.ToUpper(a.Mode)
    if a.Limited{summary+=" (limited scope)"}
    if len(a.Operations)>0{summary+=" ["+strings.Join(a.Operations,", ")+"]"}
    server:=strings.ToUpper(a.ServerReadOnly)
    if a.ServerReadOnly=="super"{server="ON (super_read_only)"}
    lines:=[]string{deviceprofile.SafeText(summary)}
    if len(a.SchemaOperations)>0{lines=append(lines,"Schema grants: "+deviceprofile.SafeText(strings.Join(a.SchemaOperations,", ")))}
    return strings.Join(lines,"\n")+"\nServer read-only: "+deviceprofile.SafeText(server)
}

func visibleDatabases(snapshot deviceprofile.Snapshot)([]string,error){
    section,ok:=snapshot.Sections["overview"];if !ok{return nil,errors.New("database list not cached; repeat with --refresh")}
    var data struct{Databases *database.Result};if json.Unmarshal(section.Data,&data)!=nil{return nil,errors.New("invalid cached database list")}
    result:=data.Databases;if result==nil{return nil,errors.New("database list not cached; repeat with --refresh")}
    names:=[]string{};seen:=map[string]bool{}
    for _,row:=range result.Rows{if len(row)!=1||row[0]==nil||*row[0]==""||len(*row[0])>64{return nil,errors.New("invalid cached database name")};name:=*row[0];if !seen[name]{names=append(names,name);seen[name]=true}}
    sort.Strings(names);return names,nil
}
func allDatabaseProfiles(snapshot deviceprofile.Snapshot)(deviceprofile.Snapshot,error){
    names,err:=visibleDatabases(snapshot);if err!=nil{return snapshot,err}
    sections:=map[string]deviceprofile.Section{"overview":snapshot.Sections["overview"]}
    for _,name:=range names{section,ok:=snapshot.Sections[database.ProfileKey(name,"")];if !ok{section=deviceprofile.Section{Source:"mysql.information_schema",Status:"not-collected",Error:"Table directory not cached; repeat with --refresh"}};sections["database: "+name]=section}
    snapshot.Sections=sections;return snapshot,nil
}
func refreshAllDatabases(ctx context.Context,s store.Store,r database.Runtime,p janus.Profile,path string)error{
    snapshot,err:=deviceprofile.Read(s,p);if err!=nil{return err};names,err:=visibleDatabases(snapshot);if err!=nil{return err}
    if len(names)>100{return errors.New("more than 100 databases; refresh selected databases individually")}
    request,cancel:=context.WithTimeout(ctx,60*time.Second);defer cancel();failed:=0
    for _,name:=range names{if request.Err()!=nil{return errors.New("database profile refresh timed out; completed observations retained")};if err:=r.RefreshProfile(request,p,path,name,"");err!=nil{failed++}}
    if failed>0{return fmt.Errorf("%d of %d database profiles failed; inspect cached profiles for details",failed,len(names))};return nil
}

func mysqlProfileFresh(s store.Store,p janus.Profile)bool{
    snapshot,err:=deviceprofile.Read(s,p);if err!=nil{return false}
    fresh:=func(key string)bool{section,ok:=snapshot.Sections[key];return ok&&section.Status=="ok"&&time.Now().Before(section.ExpiresAt)}
    if !fresh("overview"){return false}
    if p.IsMySQL(){
        var overview struct{Access database.Access}
        if json.Unmarshal(snapshot.Sections["overview"].Data,&overview)!=nil||overview.Access.Mode==""{return false}
    }
    names,err:=visibleDatabases(snapshot);if err!=nil{return false}
    for _,name:=range names{if !fresh(database.ProfileKey(name,"")){return false}};return true
}
