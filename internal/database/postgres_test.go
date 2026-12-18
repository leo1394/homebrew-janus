package database

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "net"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "testing"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgproto3"
    "github.com/jackc/pgx/v5/stdlib"

    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestPostgresConfig(t *testing.T){
    for key,value:=range map[string]string{"PGHOST":"invalid.invalid","PGPORT":"6666","PGDATABASE":"other","PGUSER":"other","PGPASSWORD":"other","PGOPTIONS":"-c role=other","PGSSLMODE":"prefer","PGPASSFILE":"/missing"}{t.Setenv(key,value)}
    cfg,err:=postgresConfig(Target{Host:"db.example.test",User:"reader",Database:"app",Port:5432},[]byte("synthetic"),nil)
    if err!=nil{t.Fatal(err)}
    if cfg.Host!="db.example.test"||cfg.Port!=5432||cfg.User!="reader"||cfg.Database!="app"||cfg.Password!="synthetic"||cfg.TLSConfig==nil||len(cfg.Fallbacks)!=0||cfg.RuntimeParams["options"]!=""{t.Fatal("unexpected external overrides")}
    if PostgresProfileKey("a","public","t")==PostgresProfileKey("a","other","t")||PostgresProfileKey("a","public","t")==PostgresProfileKey("b","public","t"){t.Fatal("cache collision")}
}

// Opt in only with an isolated, disposable loopback cluster created for Janus.
func TestPostgresLoopback(t *testing.T){
    dir:=os.Getenv("JANUS_PG_TEST_DIR");if dir==""{t.Skip("no disposable PostgreSQL cluster")}
    read:=func(name string)[]byte{b,err:=os.ReadFile(filepath.Join(dir,name));if err!=nil{t.Fatal(err)};return bytes.TrimSpace(b)}
    port,err:=strconv.Atoi(string(read("port")));if err!=nil{t.Fatal(err)}
    password:=read("pw");ctx:=context.Background()
    target:=Target{Provider:"postgresql",Host:"127.0.0.1",Port:port,User:"janus_test",Database:"postgres",TLSMode:"auto"}
    if os.Getenv("JANUS_PG_TLS_TEST")=="1"{
        testPostgresTLS(t,target,password,string(read("server.crt")));return
    }
    _,err=Open(ctx,target,password)
    var diag *ConnectionError
    if !errors.As(err,&diag)||diag.Code!="tls_unsupported"{t.Fatalf("expected explicit refusal, got %v",err)}
    testPostgresDefault(t,target,password)
    target.TLSMode="disabled"
    testPostgresCatalog(t,target,password)
    if err=VerifyCredential(ctx,janus.Profile{Platform:"database",Type:"postgresql",Host:target.Host,Port:target.Port,User:target.User,DatabaseTLS:target.TLSMode},password);err!=nil{t.Fatal("credential verification requires a persisted database",err)}
    if _,err=Open(ctx,target,[]byte("wrong"));err==nil||!strings.Contains(err.Error(),"28P01")||strings.Contains(err.Error(),"wrong"){t.Fatalf("authentication classification: %v",err)}
    missing:=target;missing.Database="janus_no_such_db"
    if _,err=Open(ctx,missing,password);err==nil||!strings.Contains(err.Error(),"3D000"){t.Fatalf("missing database: %v",err)}
    db,err:=Open(ctx,target,password);if err!=nil{t.Fatal(err)}
    s:=NewSessions(db,"test");defer s.Shutdown()
    s.profile=janus.Profile{ID:"test",Platform:"database",Type:"postgresql",Database:"postgres"}
    session,err:=s.Open(ctx);if err!=nil{t.Fatal(err)}
    query:=func(q string)Result{v,err:=s.Query(ctx,session.ID,q);if err!=nil{t.Fatalf("%s: %v",q,err)};return v}
    query("BEGIN")
    if postgresIdle(s.sessions[session.ID].conn){t.Fatal("transaction lost")}
    query("ROLLBACK")
    if !postgresIdle(s.sessions[session.ID].conn){t.Fatal("transaction still active")}
    rows:=query("SELECT 1, NULL, $$中文;$$")
    if len(rows.Rows)!=1||len(rows.Columns)!=3||rows.Rows[0][1]!=nil||*rows.Rows[0][2]!="中文;"{t.Fatal("invalid row")}
    if !query("SELECT generate_series(1,1002)").Truncated{t.Fatal("missing truncation")}
    if _,err=s.Query(ctx,session.ID,"SELECT 1; SELECT 2");err==nil{t.Fatal("multiple statements")}
    query("CREATE TABLE IF NOT EXISTS public.janus_sample (id integer PRIMARY KEY, label text)")
    query("INSERT INTO public.janus_sample VALUES(1,'synthetic_payload') ON CONFLICT DO NOTHING")
    section,err:=s.collectPostgresProfile(ctx,"postgres","public","janus_sample");if err!=nil{t.Fatal(err)}
    var profile struct{Access Access;Tables Result}
    if json.Unmarshal(section.Data,&profile)!=nil||profile.Access.Mode!="read-write"||len(profile.Tables.Rows)!=1||bytes.Contains(section.Data,[]byte("synthetic_payload")){t.Fatal("invalid metadata")}
    query("DO $$ BEGIN CREATE ROLE janus_fixture_group; EXCEPTION WHEN duplicate_object THEN NULL; END $$")
    query("DO $$ BEGIN CREATE ROLE janus_fixture_reader; EXCEPTION WHEN duplicate_object THEN NULL; END $$")
    query("GRANT janus_fixture_group TO janus_fixture_reader")
    query("GRANT SELECT(id) ON public.janus_sample TO janus_fixture_group")
    query("ALTER TABLE public.janus_sample ENABLE ROW LEVEL SECURITY")
    cfg,err:=postgresConfig(target,password,nil);if err!=nil{t.Fatal(err)}
    cfg.RuntimeParams["default_transaction_read_only"]="on"
    limited:=NewSessions(stdlib.OpenDB(*cfg,stdlib.OptionAfterConnect(func(ctx context.Context,c *pgx.Conn)error{_,err:=c.Exec(ctx,"SET ROLE janus_fixture_reader");return err})),"limited");limited.profile=s.profile;defer limited.Shutdown()
    query("CREATE DATABASE janus_connect_fixture")
    defer db.ExecContext(context.Background(),"DROP DATABASE janus_connect_fixture")
    query("REVOKE CONNECT ON DATABASE janus_connect_fixture FROM PUBLIC")
    canConnect:=func()bool{
        section:=limited.postgresCatalog(ctx)
        var list PostgresCatalog
        if section.Status!="ok"||json.Unmarshal(section.Data,&list)!=nil{t.Fatal("catalog unavailable",section.Error)}
        for _,name:=range list.Databases{if name=="janus_connect_fixture"{return true}}
        return false
    }
    if canConnect(){t.Fatal("database without CONNECT was offered")}
    query("GRANT CONNECT ON DATABASE janus_connect_fixture TO janus_fixture_group")
    if !canConnect(){t.Fatal("newly granted CONNECT missing")}
    query("REVOKE CONNECT ON DATABASE janus_connect_fixture FROM janus_fixture_group")
    if canConnect(){t.Fatal("revoked database still offered")}
    observed,err:=limited.collectPostgresProfile(ctx,"postgres","public","janus_sample");if err!=nil{t.Fatal(err)}
    var grants struct{Access Access;Tables,Columns Result}
    if json.Unmarshal(observed.Data,&grants)!=nil||grants.Access.Mode!="read-only"||grants.Access.ServerReadOnly!="on"||len(grants.Tables.Rows)!=1||*grants.Tables.Rows[0][2]!="t"||len(grants.Columns.Rows)!=1{t.Fatal("inherited column privilege, RLS or transaction setting missing",grants.Access,len(grants.Tables.Rows),len(grants.Columns.Rows))}
    invisible,err:=limited.collectPostgresProfile(ctx,"postgres","public","janus_invisible");if err!=nil||json.Unmarshal(invisible.Data,&grants)!=nil||grants.Access.Mode!="unknown"{t.Fatal("missing metadata should be unknown")}
    reader,err:=s.OpenRead(ctx);if err!=nil{t.Fatal(err)}
    readSQL:=func(statement string,args ...any)(ReadResult,error){return s.Read(ctx,reader.ID,"postgres","sql.query","",statement,args,10,2000,"public")}
    if _,err=s.Query(ctx,reader.ID,"SELECT 1");err==nil{t.Fatal("read session entered manual query")}
    if _,err=s.Read(ctx,reader.ID,"other","sql.query","","SELECT 1",nil,10,2000,"public");err==nil{t.Fatal("database mismatch")}
    if v,err:=readSQL("SELECT id,label FROM public.janus_sample WHERE id=$1 ORDER BY id DESC LIMIT 2",json.Number("1"));err!=nil||v.RowCount!=1{t.Fatal("read",err)}
    if v,err:=s.Read(ctx,reader.ID,"postgres","sql.inspect","janus_sample","",nil,10,2000,"public");err!=nil||v.RowCount!=2{t.Fatal("inspect",err)}
    query("CREATE OR REPLACE VIEW public.janus_view AS SELECT id FROM public.janus_sample")
    if _,err:=readSQL("SELECT * FROM janus_view");err==nil{t.Fatal("view allowed")}
    s.Disconnect()
    if _,err:=readSQL("SELECT 1");err==nil{t.Fatal("read after disconnect")}
}

func TestPostgresReadGrammar(t *testing.T){
    for _,q:=range []string{"SELECT pg_sleep(1)","SELECT * FROM private.t","SELECT * FROM pg_catalog.pg_authid","SELECT * FROM t; DELETE FROM t","SELECT * FROM t FOR UPDATE","SELECT * INTO t FROM x","SELECT * FROM t WHERE x=1","SELECT * FROM t WHERE x=$1","SELECT now()","SELECT * FROM t --","SELECT * FROM t JOIN x USING(id)","SELECT 1;SELECT 1","COPY t TO STDOUT","DELETE FROM t","\\dt"}{
        if ValidatePostgresRead("public",q,nil)==nil{t.Fatal(q)}
    }
    for _,q:=range []string{"SELECT 1;","SELECT COUNT(*) FROM public.items","select id, title from items order by id limit 2"}{
        if err:=ValidatePostgresRead("public",q,nil);err!=nil{t.Fatal(q,err)}
    }
    if ValidatePostgresRead("pg_catalog","SELECT * FROM pg_authid",nil)==nil{t.Fatal("system schema")}
    if mode:=postgresAccess(Result{Truncated:true},"on");mode.Mode!="unknown"||mode.ServerReadOnly!="on"{t.Fatal(mode)}
}

func testPostgresTLS(t *testing.T,target Target,password []byte,ca string){
    ctx:=context.Background()
    p:=janus.Profile{Platform:"database",Type:"postgresql",User:target.User,Host:target.Host,Port:target.Port,Database:target.Database,DatabaseTLS:"auto"}
    count:=0
    prompt:=func(_ context.Context,_ Target,pin string)trustDecision{count++;if len(pin)!=64{t.Fatal("unexpected plaintext offer")};return ""}
    if _,_,err:=openInteractive(ctx,p,password,prompt);err==nil||count!=1{t.Fatal("untrusted certificate cancellation",err)}
    db,saved,err:=openInteractive(ctx,p,password,func(_ context.Context,_ Target,pin string)trustDecision{return trustRemember})
    if err!=nil||saved.DatabaseTLSPin==""{t.Fatal("pin",err)};db.Close()
    saved.DatabaseTLSPin=strings.Repeat("0",64)
    if _,_,err:=openInteractive(ctx,saved,password,prompt);err==nil||count!=2{t.Fatal("changed pin",err)}
    p.DatabaseCA=ca;p.DatabaseTLS="verify"
    db,_,err=openInteractive(ctx,p,password,prompt);if err!=nil{t.Fatal("trusted TLS",err)};db.Close()
    p.Host="localhost"
    var diag *ConnectionError
    if _,_,err=openInteractive(ctx,p,password,prompt);!errors.As(err,&diag)||diag.Code!="tls_certificate"||count!=2{t.Fatal("strict hostname mismatch",err)}
}

func TestPostgresDefaultErrors(t *testing.T){
    for _,tc:=range []struct{name,user,code string;implicit,retry bool}{
        {"missing","reader","3D000",true,true},
        {"explicit same name","reader","3D000",false,false},
        {"postgres role","postgres","3D000",true,false},
        {"login","reader","28P01",true,false},
        {"permission","reader","42501",true,false},
        {"offline","reader","57P03",true,false},
    }{t.Run(tc.name,func(t *testing.T){
        l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer l.Close()
        port:=l.Addr().(*net.TCPAddr).Port
        r:=Runtime{Store:store.Store{Root:filepath.Join(t.TempDir(),"registry")}}
        p,a,_,err:=r.Store.PrepareDatabase("postgresql",tc.user,"127.0.0.1",port,tc.user,"","disabled");if err!=nil{t.Fatal(err)}
        names:=make(chan string,4)
        go func(){
            defer close(names)
            for{
                conn,err:=l.Accept();if err!=nil{return}
                conn.SetDeadline(time.Now().Add(3*time.Second))
                server:=pgproto3.NewBackend(conn,conn)
                msg,err:=server.ReceiveStartupMessage();if err!=nil{conn.Close();return}
                startup,ok:=msg.(*pgproto3.StartupMessage);if !ok{conn.Close();return}
                name:=startup.Parameters["database"];names<-name
                code:=tc.code;if name=="postgres"&&tc.user!="postgres"{code="42501"}
                server.Send(&pgproto3.ErrorResponse{Severity:"FATAL",Code:code,Message:"synthetic private error"})
                _=server.Flush();conn.Close()
            }
        }()
        start:=Startup{ImplicitPostgres:tc.implicit,Profile:p,Account:a,Enroll:true,Pending:true}
        ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
        _,_,err=r.openStartup(ctx,&start,p,[]byte("synthetic"),nil);l.Close()
        var got []string;for name:=range names{got=append(got,name)}
        want,code:=tc.user,tc.code
        if tc.retry{want+=",postgres";code="42501"}
        if strings.Join(got,",")!=want||err==nil||!strings.Contains(err.Error(),code)||strings.Contains(err.Error(),"synthetic private"){t.Fatal(got,err)}
        if rows,err:=r.Store.List();err!=nil||len(rows)!=0{t.Fatal("failed login registered a device")}
    })}
}

func testPostgresDefault(t *testing.T,target Target,password []byte){
    t.Helper()
    r:=Runtime{Store:store.Store{Root:filepath.Join(t.TempDir(),"registry")}}
    ctx:=context.Background()
    p,a,_,err:=r.Store.PrepareDatabase("postgresql",target.User,target.Host,target.Port,target.User,"","auto");if err!=nil{t.Fatal(err)}
    start:=Startup{ImplicitPostgres:true,Profile:p,Account:a,Enroll:true,Pending:true}
    prompts:=0
    prompt:=func(_ context.Context,_ Target,fp string)trustDecision{prompts++;if fp!=""{t.Fatal("unexpected certificate")};return trustOnce}
    db,selected,err:=r.openStartup(ctx,&start,p,password,prompt);if err!=nil{t.Fatal(err)}
    var name string
    if err=db.QueryRowContext(ctx,"SELECT current_database()").Scan(&name);err!=nil||name!="postgres"||selected.Database!=name||selected.AccountID!=a.ID||!start.Pending||prompts!=1{t.Fatal("wrong fallback target or approval",err)}
    db.Close()
    saved,err:=r.Store.RegisterDatabase(selected,a);if err!=nil{t.Fatal(err)}
    if err=r.Store.Rename(saved.ID,"existing");err!=nil{t.Fatal(err)}
    p,a,pending,err:=r.Store.PrepareDatabase("postgresql",target.User,target.Host,target.Port,target.User,"","auto")
    if err!=nil||pending||p.ID!=saved.ID{t.Fatal("role database created a second device",err)}
    start=Startup{ImplicitPostgres:true,Profile:p,Account:a}
    db,selected,err=r.openStartup(ctx,&start,p,password,prompt);if err!=nil{t.Fatal(err)}
    db.Close()
    if start.Pending||selected.ID!=saved.ID||selected.Name!="existing"||prompts!=2{t.Fatal("fallback failed to reuse saved device")}
    db,selected,err=r.openStartup(ctx,&start,p,password,func(context.Context,Target,string)trustDecision{return trustRemember})
    if err!=nil{t.Fatal(err)};db.Close()
    owner,err:=r.saveAuthenticatedProfile(start,selected)
    if err!=nil||owner.Database!="postgres"||owner.ID!=saved.ID{t.Fatal("lost fallback database on transport update",err)}
    record,err:=r.Store.Get(saved.ID)
    if err!=nil||record.Database!=""||record.DatabaseTLS!="disabled"{t.Fatal("incorrect persisted transport",err)}
}

func testPostgresCatalog(t *testing.T,target Target,password []byte){
    t.Helper()
    r:=Runtime{Store:store.Store{Root:filepath.Join(t.TempDir(),"registry")}}
    ctx:=context.Background()
    p,a,_,err:=r.Store.PrepareDatabase("postgresql",target.User,target.Host,target.Port,"postgres","","disabled");if err!=nil{t.Fatal(err)}
    p,err=r.Store.RegisterDatabase(p,a);if err!=nil{t.Fatal(err)}
    db,err:=Open(ctx,target,password);if err!=nil{t.Fatal(err)}
    section:=postgresCatalog(ctx,db,p.Database)
    var catalog PostgresCatalog
    if json.Unmarshal(section.Data,&catalog)!=nil{t.Fatal(section.Error)}
    index:=-1
    for i,name:=range catalog.Databases{if name=="template1"{index=i};if name=="template0"{t.Fatal("datallowconn was ignored")}}
    if index<0{t.Fatal("accessible template missing")}
    var out bytes.Buffer
    selected,profile,err:=r.chooseBeforeServing(ctx,p,db,password,strings.NewReader(strconv.Itoa(index)+"\n"),&out,nil)
    if err!=nil{t.Fatal(err)};defer selected.Close()
    var actual string
    if err=selected.QueryRowContext(ctx,"SELECT current_database()").Scan(&actual);err!=nil||actual!="template1"||profile.Database!=actual||profile.ID!=p.ID||!strings.HasPrefix(out.String(),"databases ["){t.Fatal("incorrect startup database",err)}
    if r.PostgresEntry(p)!="postgres"{t.Fatal("expected working bootstrap database")}
    if names,err:=r.saveCatalog(p,deviceprofile.Failure(catalogSource,catalogFailure));err==nil||len(names)!=0{t.Fatal("used stale list")}
    snapshot,err:=deviceprofile.Read(r.Store,p);if err!=nil{t.Fatal(err)}
    old:=snapshot.Sections[PostgresCatalogKey]
    if old.Status!="failed"||len(old.Data)==0{t.Fatal("lost last observation")}
}
