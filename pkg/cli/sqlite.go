package cli

import (
    "github.com/leo1394/homebrew-janus/internal/sqlresult"
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/signal"
    "sort"
    "strconv"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/mobile"
    sqlite "github.com/leo1394/homebrew-janus/internal/mobilesqlite"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func savedDevices(s store.Store)([]janus.Profile,error){
    rows,err:=s.List();if err!=nil{return nil,err}
    targets,err:=savedSQLiteTargets(s,rows);if err!=nil{return nil,err}
    for _,t:=range targets{rows=append(rows,t.Profile())}
    return rows,nil
}

func savedSQLiteTargets(s store.Store,rows []janus.Profile)([]sqlite.Target,error){
    targets,err:=sqlite.List(s);if err!=nil{return nil,err}
    ids:=map[string]bool{}
    for _,p:=range rows{ids[displayID(p.ID)]=true}
    for _,t:=range targets{
        if ids[displayID(t.ID)]{return nil,errors.New("AMBIGUOUS_TARGET: conflicting saved device IDs")}
        ids[displayID(t.ID)]=true
    }
    return targets,nil
}

func sqliteCommand(cmd *cobra.Command,s store.Store,r *mobile.Runtime,args []string)error{
    var app,database,mode string
    var readonly bool
    sub:=&cobra.Command{Use:"sqlite [MOBILE_ID]",Short:"Inspect an authorized mobile SQLite database. Starts read-only.",
        Args:cobra.MaximumNArgs(1),SilenceUsage:true,SilenceErrors:true}
    sub.SetUsageTemplate(strings.ReplaceAll(sub.UsageTemplate(),"{{.UseLine}}","janus spawn {{.UseLine}}"))
    sub.SetOut(cmd.OutOrStdout());sub.SetErr(cmd.ErrOrStderr())
    sub.Flags().StringVar(&app,"app","","Android package or iOS bundle ID")
    sub.Flags().StringVar(&database,"database","","Registered database ID or unique file name")
    sub.Flags().StringVar(&mode,"mode","auto","auto, live or snapshot")
    sub.Flags().BoolVar(&readonly,"readonly",false,"Lock this session to read-only")
    sub.RunE=func(_ *cobra.Command,argv []string)error{
        t:=sqlite.Target{App:app,Database:database,Mode:mode,Locked:readonly}
        if len(argv)>0{t.Mobile=argv[0]}
        return runSQLite(cmd,s,r,t,false)
    }
    sub.SetArgs(args)
    return sub.ExecuteContext(cmd.Context())
}

func sqlitePick(cmd *cobra.Command,prompt selector.Prompt,list []selector.Candidate)(int,error){
    f,ok:=cmd.InOrStdin().(*os.File)
    if !ok||!term.IsTerminal(int(f.Fd())){return 0,fmt.Errorf("%s: specify a unique target in non-interactive mode",prompt.Title)}
    item,ok,err:=selector.SelectOne(cmd.Context(),f,cmd.ErrOrStderr(),prompt,list)
    if err!=nil{return 0,err};if !ok{return 0,errors.New("APPROVAL_CANCELLED")}
    n,err:=strconv.Atoi(item.Path)
    if err!=nil||n<0||n>=len(list)||list[n].Disabled{return 0,errors.New("invalid selection")}
    return n,nil
}

func sqliteDatabaseIndex(cmd *cobra.Command,choices []selector.Candidate,mode string,interactive bool)(int,error){
    index:=-1
    for i,choice:=range choices{
        if choice.Disabled{continue}
        if index>=0{
            if !interactive{return 0,errors.New("AMBIGUOUS_TARGET: specify a unique database id")}
            return sqlitePick(cmd,selector.Prompt{Title:"Select database"},choices)
        }
        index=i
    }
    if index>=0{return index,nil}
    if mode=="live"{return 0,errors.New("LIVE_UNAVAILABLE: no live provider. No database copied")}
    return 0,errors.New("NO_DATABASES: no selectable database in the requested mode")
}

func runSQLite(cmd *cobra.Command,s store.Store,r *mobile.Runtime,t sqlite.Target,profileOnly bool)error{
    ctx:=cmd.Context()
    if t.Mode!="auto"&&t.Mode!="snapshot"&&t.Mode!="live"{return errors.New("expected --mode auto, live or snapshot")}
    d,err:=chooseMobile(cmd,mobileDiscovery(cmd,r),t.Mobile,"sqlite");if err!=nil{return err}
    if t.ID!=""&&d.DisplayID()!=t.Mobile{return errors.New("TARGET_CHANGED")}
    in,ok:=cmd.InOrStdin().(*os.File)
    interactive:=ok&&term.IsTerminal(int(in.Fd()))
    reader:=bufio.NewReader(cmd.InOrStdin())
    approve:=func(msg string)bool{
        fmt.Fprintf(cmd.ErrOrStderr(),"%s · %s\n%s [y/N] ",mobile.Safe(d.Name),mobile.Safe(t.App),msg)
        if !interactive{fmt.Fprintln(cmd.ErrOrStderr(),"interactive confirmation required");return false}
        line,e:=reader.ReadString('\n')
        return e==nil&&strings.EqualFold(strings.TrimSpace(line),"y")
    }
    session,apps,err:=sqlite.Inspect(ctx,r,d,approve);if err!=nil{return err}
    defer session.Close()
    var choices []selector.Candidate
    recent:=map[string]time.Time{}
    if t.App==""{
        targets,err:=sqlite.List(s);if err!=nil{return err}
        for _,target:=range targets{
            if target.Mobile==session.Mobile&&target.User==session.User&&target.Observed.After(recent[target.App]){
                recent[target.App]=target.Observed
            }
        }
        sort.SliceStable(apps,func(i,j int)bool{return recent[apps[i]].After(recent[apps[j]])})
    }
    found:=false
    for i,app:=range apps{
        if app==t.App{found=true}
        detail:="iOS · developer container"
        if d.Platform=="android"{detail="Android user "+session.User+" · check debug access on selection"}
        if !recent[app].IsZero(){detail="previously opened · "+detail}
        choices=append(choices,selector.Candidate{Name:app,Path:strconv.Itoa(i),Detail:detail})
    }
    if t.App==""{
        i,err:=sqlitePick(cmd,selector.Prompt{Title:"Select application",Searchable:true},choices);if err!=nil{return err};t.App=apps[i]
    }else if !found{return errors.New("APP_UNAVAILABLE: no matching application in the selected user or accessible developer containers")}
    probe,cancel:=context.WithTimeout(ctx,90*time.Second);defer cancel()
    if err=session.Discover(probe,t.App,t.Mode,t.Database);err!=nil{return err}
    choices=nil
    var matches []sqlite.Entry
    for _,e:=range session.Entries{
        if t.Database!=""&&t.Database!=e.ID&&t.Database!=e.Name{continue}
        route:=session.Route(e)
        choices=append(choices,selector.Candidate{Name:e.Name,Path:strconv.Itoa(len(matches)),Detail:e.ID+" · "+route,Disabled:route==""})
        matches=append(matches,e)
    }
    if len(matches)==0{return errors.New("NO_DATABASES: requested database is not available")}
    if t.ID!=""&&len(matches)>1{return errors.New("AMBIGUOUS_TARGET: reselect the database")}
    index,err:=sqliteDatabaseIndex(cmd,choices,t.Mode,interactive);if err!=nil{return err}
    var previous *sqlite.Target
    if t.ID!=""{previous=&t}
    session.Locked=t.Locked
    open,cancelOpen:=context.WithTimeout(ctx,75*time.Second);defer cancelOpen()
    if err=session.Open(open,matches[index],previous);err!=nil{return err}
    if err=session.ProfileSchema(open);err!=nil{return err}
    if err=sqlite.Save(s,&session.Target);err!=nil{return err}
    if profileOnly{return nil}
    fmt.Fprintf(cmd.OutOrStdout(),"[Janus] Connected to %s on %s. ID %s\n",session.Name,session.Device,displayID(session.ID))
    return sqliteShell(cmd,s,session,reader,interactive)
}

func sqliteProfile(cmd *cobra.Command,s store.Store,r *mobile.Runtime,p janus.Profile,phones map[string]mobile.History,refresh,asJSON bool)error{
    t,err:=sqlite.Get(s,p.ID);if err!=nil{return err}
    if refresh{
        if err=runSQLite(cmd,s,r,t,true);err!=nil{return err}
        t,err=sqlite.Get(s,p.ID);if err!=nil{return err}
    }
    out:=cmd.OutOrStdout()
    udid:=""
    if h,ok:=phones[t.Mobile];ok&&h.Platform=="ios"&&t.Platform=="ios"{udid=h.ID}
    if asJSON{
        return json.NewEncoder(out).Encode(struct{
            sqlite.Target
            UDID string `json:"udid,omitempty"`
        }{t,udid})
    }
    fields:=[][]string{{"Name",t.Profile().Name},{"Device ID",displayID(t.ID)},{"Platform","database / sqlite"},
        {"Phone",t.Device},{"Mobile ID",t.Mobile},{"Mobile platform",t.Platform}}
    if udid!=""{fields=append(fields,[]string{"UDID",udid})}
    fields=append(fields,[]string{"Application",t.App},[]string{"Database",t.Name},[]string{"Provider",t.Provider},
        []string{"User version",t.Version},[]string{"Observed",t.Observed.Format(time.RFC3339)})
    fmt.Fprintln(out,displayTable(fields))
    result:=engine.Result{Columns:[]string{"Table","Columns","Indexes"}}
    for _,table:=range t.Tables{
        result.Rows=append(result.Rows,sqlresult.Fields(table.Name,strings.Join(table.Columns,", "),strings.Join(table.Indexes,", ")))
    }
    if err=sqlresult.Print(out,result,"table");err!=nil{return err}
    if t.Partial{fmt.Fprintln(out,"Partial schema")}
    return nil
}

func sqliteInfo(out io.Writer,s *sqlite.Session,mode string)error{
    rights:="read-only";if s.Writable(){rights="read-write"}
    result:=engine.Result{Columns:[]string{"Property","Value"},Rows:[][]engine.Cell{
        sqlresult.Fields("Application",s.App),sqlresult.Fields("Database",s.Database),sqlresult.Fields("Name",s.Name),
        sqlresult.Fields("Provider",s.Provider),sqlresult.Fields("Access",rights),sqlresult.Fields("User version",s.Version),
    }}
    if s.Captured!=nil{result.Rows=append(result.Rows,sqlresult.Fields("Snapshot captured",s.Captured.Format(time.RFC3339)))}
    return sqlresult.PrintCommand(out,result,mode,".info")
}

func sqliteDatabases(out io.Writer,s *sqlite.Session,mode string)error{
    result:=engine.Result{Columns:[]string{"ID","Database","Provider","Current"}}
    for _,e:=range s.Entries{
        provider:=s.Route(e);if provider==""{provider="unavailable"}
        current:="";if e.ID==s.Database{current="*"}
        result.Rows=append(result.Rows,sqlresult.Fields(e.ID,e.Name,provider,current))
    }
    return sqlresult.PrintCommand(out,result,mode,".databases")
}

// A trailing \G is a display request only when it terminates unquoted SQL.
func sqliteStatement(buf string)(string,bool){
    if sqlresult.StatementComplete(buf,true){return buf,false}
    trimmed:=strings.TrimSpace(buf)
    if sql,ok:=strings.CutSuffix(trimmed,"\\G");ok&&sqlresult.StatementComplete(sql+";",true){
        return sql+";",true
    }
    return "",false
}

const sqliteHelp = `Janus SQLite commands
  .tables             List tables and views
  .schema [TABLE]     Show formatted CREATE statements
  .columns TABLE      Show fields, types, defaults and primary key positions
  .indexes TABLE      List indexes for a table
  .databases          List discovered databases and access methods
  .info               Show the current database, access method and permissions
  .mode table|json|vertical
                      Table mode shows wide results vertically
  .refresh            Refresh the schema or reload the snapshot
  .write              Request write access on an eligible Android connection
  .readonly           Return to read-only access
  .help               Show this help
  .quit, exit, \q     Close the session

Enter dot commands on their own line without a semicolon.
End SQL statements with a semicolon, e.g. SELECT * FROM products LIMIT 5;
Use \G instead of ; for one vertical result, e.g. SELECT * FROM products LIMIT 1\G
Press Ctrl+C to clear unfinished SQL or cancel a running query.`

func sqliteShell(cmd *cobra.Command,st store.Store,s *sqlite.Session,reader *bufio.Reader,tty bool)error{
    out:=cmd.OutOrStdout()
    if err:=sqliteInfo(out,s,"table");err!=nil{return err}
    if tty{fmt.Fprintln(out,"Type .help for commands or .tables to list tables and views.")}
    ctx,cancel:=context.WithCancel(cmd.Context());defer cancel()
    type input struct{line string;err error}
    lines:=make(chan input)
    go func(){
        scanner:=bufio.NewScanner(reader);scanner.Buffer(nil,engine.MaxSQL+1)
        for scanner.Scan(){select{case lines<-input{line:scanner.Text()}:case <-ctx.Done():return}}
        select{case lines<-input{err:scanner.Err()}:case <-ctx.Done():return}
        close(lines)
    }()
    interrupts:=make(chan os.Signal,1)
    signal.Notify(interrupts,os.Interrupt);defer signal.Stop(interrupts)
    timer:=time.NewTimer(engine.Idle);defer timer.Stop()
    check:=time.NewTicker(2*time.Second);defer check.Stop()
    valid:=func()bool{t,e:=sqlite.Get(st,s.ID);return e==nil&&t.Epoch==s.Epoch}
    var buf string
    outputMode:="table"
    mode:="live";if s.Captured!=nil{mode="snapshot"}
    for{
        if tty{if buf==""{access:="ro";if s.Writable(){access="rw"};fmt.Fprintf(out,"sqlite[%s:%s]> ",mode,access)}else{fmt.Fprint(out,"    ...> ")}}
        var next input
        wait:
        for{
            select{
            case <-ctx.Done():return ctx.Err()
            case <-interrupts:buf="";fmt.Fprintln(out);break wait
            case <-timer.C:return errors.New("SESSION_EXPIRED")
            case <-check.C:if !valid(){return errors.New("SESSION_EXPIRED")}
            case line,ok:=<-lines:
                if !ok{if strings.TrimSpace(buf)!=""{return errors.New("incomplete SQL statement")};return nil}
                if line.err!=nil{return errors.New("SQL exceeds input limit")}
                next=line;break wait
            }
        }
        if !timer.Stop(){select{case <-timer.C:default:}}
        timer.Reset(engine.Idle)
        line:=strings.TrimSpace(next.line)
        if line==""&&buf==""{continue}
        if !valid(){return errors.New("SESSION_EXPIRED")}
        sql,dot:="",""
        resultMode:=outputMode
        if buf==""&&(line=="exit"||line=="\\q"||line==".quit"){return nil}
        if buf==""&&strings.HasPrefix(line,"."){
            parts:=strings.Fields(line);arg:=strings.TrimSpace(line[len(parts[0]):])
            dot=parts[0]
            switch dot{
            case ".help":fmt.Fprintln(out,sqliteHelp);continue
            case ".info":
                if err:=sqliteInfo(out,s,outputMode);err!=nil{return err}
                continue
            case ".databases":
                if err:=sqliteDatabases(out,s,outputMode);err!=nil{return err}
                continue
            case ".mode":
                if arg!="table"&&arg!="json"&&arg!="vertical"{fmt.Fprintln(out,".mode table|json|vertical");continue}
                outputMode=arg;continue
            case ".write":
                if !tty{return errors.New("READ_ONLY: interactive session required")}
                if err:=s.RequestWrite(ctx);err!=nil{if sqlite.Fatal(err){return err};fmt.Fprintln(out,err)}else if err=sqliteInfo(out,s,outputMode);err!=nil{return err}
                continue
            case ".readonly":s.ReadOnly();fmt.Fprintln(out,"Read-only");continue
            case ".refresh":
                err:=s.Refresh(ctx)
                if err==nil{err=s.ProfileSchema(ctx)}
                if err==nil{err=sqlite.Save(st,&s.Target)}
                if err!=nil{fmt.Fprintln(out,err);if sqlite.Fatal(err)&&s.Captured==nil{return err}}else if err=sqliteInfo(out,s,outputMode);err!=nil{return err}
                continue
            case ".tables":
                fields:="name AS 'Name', type AS 'Type'";if outputMode=="json"{fields="name"}
                sql="SELECT "+fields+" FROM sqlite_master WHERE type IN ('table','view') ORDER BY name"
            case ".schema":
                sql="SELECT sql FROM sqlite_master WHERE sql IS NOT NULL"
                if arg!=""{sql+=" AND tbl_name="+sqlite.Quote(arg)}
                sql+=" ORDER BY tbl_name, type IN ('index','trigger'), type, name"
            case ".columns",".indexes":
                if arg==""{fmt.Fprintln(out,"Table name required");continue}
                op:="table_info";if parts[0]==".indexes"{op="index_list"}
                sql="PRAGMA "+op+"("+sqlite.Quote(arg)+")"
            default:fmt.Fprintln(out,"Unknown command. Type .help for available commands.");continue
            }
        }else{
            if len(buf)+len(next.line)+1>engine.MaxSQL{return errors.New("SQL exceeds 256 KiB")}
            buf+=next.line+"\n"
            statement,vertical:=sqliteStatement(buf)
            if statement==""{continue}
            if vertical{resultMode="vertical"}
            sql=statement;buf=""
        }
        query,stop:=context.WithCancel(ctx)
        done:=make(chan struct{})
        go func(){
            defer close(done)
            for{
                select{
                case <-interrupts:stop();return
                case <-query.Done():return
                case <-check.C:if !valid(){stop();return}
                }
            }
        }()
        result,err:=s.Query(query,sql)
        stop();<-done
        if err!=nil{
            if sqlite.Fatal(err)||!tty{return err}
            fmt.Fprintln(cmd.ErrOrStderr(),err);continue
        }
        if !valid(){return errors.New("SESSION_EXPIRED")}
        if err=sqlresult.PrintCommand(out,result,resultMode,dot);err!=nil{return err}
    }
}
