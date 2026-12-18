package cli

import (
    "bytes"
    "context"
    "encoding/json"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strconv"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/internal/sessionserve"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestPostgresSelection(t *testing.T){
    cmd,err:=New(Options{Store:store.Store{Root:t.TempDir()}});if err!=nil{t.Fatal(err)}
    cmd.SetIn(strings.NewReader(""))
    pick:=postgresPicker(cmd);ctx:=context.Background()
    if _,err:=pick(ctx,nil);err==nil{t.Fatal("no databases must not start a client")}
    if i,err:=pick(ctx,[]string{"app"});err!=nil||i!=0{t.Fatal("one database should bypass picker",err)}
    if _,err:=pick(ctx,[]string{"app","reports"});err==nil||!strings.Contains(err.Error(),"-d NAME"){t.Fatal("ambiguous selection should require a target",err)}
}

func TestPostgresTerminal(t *testing.T){
    for _,q:=range []string{"SELECT $$a;\nb$$;","SELECT $tag$;$tag$; -- done","SELECT 'a'';b';","SELECT \"a;b\"; /* /* nested */ */","SELECT E'a\\';b';"}{
        if !postgresComplete(q){t.Fatal(q)}
    }
    for _,q:=range []string{"SELECT $tag$a;","SELECT ';","SELECT \"a;","SELECT 1 /* ;","SELECT 1 -- ;"}{if postgresComplete(q){t.Fatal(q)}}
    for _,line:=range []string{"\\dt","\\dv","\\d public.orders","\\d items","\\l","\\dn","\\du"}{if _,err:=postgresMeta(line);err!=nil{t.Fatal(line)}}
    if _,err:=postgresMeta("\\d public.bad'");err==nil{t.Fatal("invalid metadata name")}
    var buf bytes.Buffer
    name:=strings.Repeat("中文",60)
    if err:=printPostgres(&buf,database.Result{Columns:[]string{"label","status"},Rows:[][]*string{{&name,nil}},Truncated:true},"table");err!=nil{t.Fatal(err)}
    for _,want:=range []string{"中文","NULL","truncated","1. row"}{if !strings.Contains(buf.String(),want){t.Fatal("missing",want)}}
    for _,kind:=range []string{"postgresql","postgres","pg"}{
        cmd,err:=New(Options{Store:store.Store{Root:t.TempDir()}});if err!=nil{t.Fatal(err)}
        buf.Reset();cmd.SetOut(&buf);cmd.SetErr(&buf);cmd.SetArgs([]string{"spawn",kind,"--help"})
        if err:=cmd.Execute();err!=nil||!strings.Contains(buf.String(),"5432")||!strings.Contains(buf.String(),"-d, --database"){t.Fatal(kind,err)}
        if flags,_:=completeSpawn(cmd,[]string{kind},"-");!strings.Contains(","+strings.Join(flags,",")+",",",-d,"){t.Fatal("database shorthand missing")}
        if modes,_:=completeSpawn(cmd,[]string{kind,"--tls"},"");len(modes)!=3{t.Fatal("completion")}
    }
}

// Exercise the CLI and JSON-lines service against a real Janus owner without
// accessing the developer's registry or Keychain.
func TestPostgresOwnerLoopback(t *testing.T){
    dir:=os.Getenv("JANUS_PG_TEST_DIR");if dir==""||os.Getenv("JANUS_PG_TLS_TEST")!="1"{t.Skip("no isolated TLS cluster")}
    read:=func(name string)[]byte{b,err:=os.ReadFile(filepath.Join(dir,name));if err!=nil{t.Fatal(err)};return bytes.TrimSpace(b)}
    port,err:=strconv.Atoi(string(read("port")));if err!=nil{t.Fatal(err)}
    root,err:=os.MkdirTemp("/private/tmp","januspg-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    s:=store.Store{Root:root};ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
    p,a,_,err:=s.PrepareDatabase("postgresql","janus_test","127.0.0.1",port,"postgres",string(read("server.crt")),"verify");if err!=nil{t.Fatal(err)}
    db,err:=database.Open(ctx,database.ProfileTarget(p),read("pw"));if err!=nil{t.Fatal(err)}
    p,err=s.RegisterDatabase(p,a);if err!=nil{t.Fatal(err)}
    if err=s.Rename(p.ID,"pg_local");err!=nil{t.Fatal(err)}
    p,err=s.Get(p.ID);if err!=nil||p.Database!=""{t.Fatal("saved device has a database",err)}
    p.Database="postgres"
    path:=filepath.Join(root,p.Type,"demo.sock");if err=os.Mkdir(filepath.Dir(path),0700);err!=nil{t.Fatal(err)}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)}
    if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
    owner:=database.NewDeviceSessions(db,p);done:=make(chan error,1)
    go func(){done<-database.Serve(ctx,listener,owner)}()
    defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
    run:=func(input string,args ...string)string{
        cmd,err:=New(Options{Store:s});if err!=nil{t.Fatal(err)}
        buf:=new(bytes.Buffer);cmd.SetIn(strings.NewReader(input));cmd.SetOut(buf);cmd.SetErr(buf);cmd.SetArgs(args)
        if err=cmd.ExecuteContext(ctx);err!=nil{t.Fatal(args[0],err)}
        return buf.String()
    }
    for _,flag:=range []string{"--database","-d"}{
        if !strings.Contains(run("","spawn","postgres",p.User+"@"+p.Host,"-p",strconv.Itoa(port),flag,p.Database,"--no-client"),"device reused"){t.Fatal("failed to select existing PostgreSQL database",flag)}
    }
    catalog:=func()database.PostgresCatalog{
        t.Helper()
        snapshot,err:=deviceprofile.Read(s,p);if err!=nil{t.Fatal(err)}
        section:=snapshot.Sections[database.PostgresCatalogKey]
        var list database.PostgresCatalog
        if section.Status!="ok"||json.Unmarshal(section.Data,&list)!=nil{t.Fatal("missing catalog")}
        return list
    }
    if catalog().Via!="postgres"||!strings.Contains(run("","profile","pg_local"),"Databases (CONNECT)"){t.Fatal("spawn --no-client did not collect a database list")}
    var listed []struct{ID,Type string;Connected bool}
    if json.Unmarshal([]byte(run("","devices","--json")),&listed)!=nil||len(listed)!=1||listed[0].Type!="postgresql"||!listed[0].Connected{t.Fatal("saved PostgreSQL device missing")}
    out:=run("SELECT 1;\nBEGIN;\n\\c missing\nROLLBACK;\n\\c "+strings.Repeat("x",64)+"\nSELECT $$中文;\ntext$$,NULL;\n\\dt\n\\d pg_catalog.pg_class\n\\q\n","connect","pg_local","-d","postgres")
    for _,want:=range []string{"transaction before switching","invalid PostgreSQL database name","中文","NULL","relname"}{if !strings.Contains(out,want){t.Fatal("missing",want)}}
    run("","profile","pg_local","--refresh","--schema","public")
    // This opt-in fixture owns a newly initialized, disposable cluster.
    // Hide template1 only here so that postgres is initially the sole choice.
    single:=os.Getenv("JANUS_PG_FRESH_CLUSTER")=="1"
    if single{
        if _,err=db.ExecContext(ctx,"ALTER DATABASE template1 ALLOW_CONNECTIONS false");err!=nil{t.Fatal(err)}
        defer db.ExecContext(context.Background(),"ALTER DATABASE template1 ALLOW_CONNECTIONS true")
        if !strings.Contains(run("SELECT current_database() AS db;\n\\q\n","connect",p.Name),"| postgres |")||len(catalog().Databases)!=1{t.Fatal("sole database was not selected directly")}
    }
    // A second database on this device must get a new physical session. A failed switch
    // above must leave the first one usable.
    session,err:=owner.Open(ctx);if err!=nil{t.Fatal(err)}
    check,err:=owner.Query(ctx,session.ID,"SELECT 1 FROM pg_catalog.pg_database WHERE datname='janus_fixture_alt'");if err!=nil{t.Fatal(err)}
    if len(check.Rows)==0{if _,err=owner.Query(ctx,session.ID,"CREATE DATABASE janus_fixture_alt");err!=nil{t.Fatal(err)}}
    if err=owner.Close(session.ID);err!=nil{t.Fatal(err)}
    // A fresh-looking one-database cache must never skip a live catalog query.
    stale:=deviceprofile.Observation("postgresql.pg_database","ok",database.PostgresCatalog{Via:p.Database,Databases:[]string{p.Database}},time.Hour)
    if !single{if err=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{database.PostgresCatalogKey:stale});err!=nil{t.Fatal(err)}}
    cmd,err:=New(Options{Store:s});if err!=nil{t.Fatal(err)}
    cmd.SetIn(strings.NewReader(""));cmd.SetOut(io.Discard);cmd.SetErr(io.Discard);cmd.SetArgs([]string{"connect","pg_local"})
    if err=cmd.ExecuteContext(ctx);err==nil||!strings.Contains(err.Error(),"-d NAME"){t.Fatal("silently entered stale database",err)}
    names:=strings.Join(catalog().Databases,",")
    if !strings.Contains(names,"janus_fixture_alt")||strings.Contains(names,"template0"){t.Fatal("incorrect live database discovery")}
    alt,account,pending,err:=s.PrepareDatabase(p.Type,p.User,p.Host,p.Port,"janus_fixture_alt",p.DatabaseCA,"verify");if err!=nil{t.Fatal(err)}
    altDB,err:=database.Open(ctx,database.ProfileTarget(alt),read("pw"));if err!=nil{t.Fatal(err)}
    if pending||alt.ID!=p.ID||account!=a||alt.Name!=p.Name{t.Fatal("database created a second identity")}
    altPath:=filepath.Join(root,p.Type,"alt.sock")
    second,err:=net.ListenUnix("unix",&net.UnixAddr{Name:altPath,Net:"unix"});if err!=nil{t.Fatal(err)}
    if err=os.Chmod(altPath,0600);err!=nil{t.Fatal(err)}
    altDone:=make(chan error,1)
    go func(){altDone<-database.Serve(ctx,second,database.NewDeviceSessions(altDB,alt))}()
    defer func(){cancel();if err:=<-altDone;err!=nil{t.Error(err)}}()
    testPostgresPickerPTY(t,root)
    if !strings.Contains(run("\\c janus_fixture_alt\nSELECT current_database() AS db;\n\\q\n","connect","pg_local","-d","postgres"),"| janus_fixture_alt |"){t.Fatal("database switch failed")}
    if catalog().Via!=alt.Database{t.Fatal("switch did not refresh the database list")}
    if err=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{database.PostgresCatalogKey:deviceprofile.Observation("postgresql.pg_database","ok",database.PostgresCatalog{Via:p.Database,Databases:[]string{p.Database}},time.Hour)});err!=nil{t.Fatal(err)}
    if !strings.Contains(run("SELECT current_database();\n\\q\n","connect",p.Name,"--database",alt.Database),alt.Database){t.Fatal("wrong explicit database")}
    if catalog().Via!=alt.Database||len(catalog().Databases)<2{t.Fatal("explicit connect did not refresh the catalog")}
    if !strings.Contains(run("","spawn","pg",p.User+"@"+p.Host,"-p",strconv.Itoa(port),"-d",alt.Database,"--no-client"),"device reused"){t.Fatal("spawn did not reuse the second owner")}
    if rows,err:=s.List();err!=nil||len(rows)!=1||rows[0].Database!=""{t.Fatal("unexpected database records")}
    run("","profile",alt.Name,"--refresh","--database",alt.Database)
    var summary struct{Instance databaseInstance}
    if err=json.Unmarshal([]byte(run("","profile",p.Name,"--show-all","--refresh","--json")),&summary);err!=nil{t.Fatal(err)}
    active:=map[string]bool{}
    for _,entry:=range summary.Instance.Databases{
        if entry.Connected!=nil&&*entry.Connected{active[entry.Name]=true;if entry.Status!="fresh"{t.Fatal("active database metadata not refreshed")}}
    }
    if summary.Instance.Engine!="postgresql"||summary.Instance.Version==""||!active[p.Database]||!active[alt.Database]||len(active)!=2{t.Fatal("incorrect PostgreSQL instance directory")}
    if !strings.Contains(run("","profile",alt.Name,"--json"),"janus_fixture_alt"){t.Fatal("incorrect database profile")}
    client,err:=database.Dial(ctx,path);if err!=nil{t.Fatal(err)}
    opened,err:=client.Call(ctx,database.Request{Method:"read-open",Database:p.Database,Schema:"public"});if err!=nil{t.Fatal(err)}
    if _,err=client.Call(ctx,database.Request{Method:"read",SessionID:opened.Session.ID,Database:p.Database,Schema:"other",Operation:"sql.query",SQL:"SELECT 1",MaxRows:1,Timeout:2000});err==nil{t.Fatal("schema switch on read session")}
    client.Close()
    input,writer:=io.Pipe();reader,output:=io.Pipe();defer writer.Close();defer reader.Close()
    go func(){defer input.Close();defer output.Close();_ = sessionserve.Serve(ctx,s,"",input,output,15*time.Minute)}()
    decoder:=json.NewDecoder(reader)
    call:=func(method string,params map[string]any)map[string]any{
        if err:=json.NewEncoder(writer).Encode(map[string]any{"version":1,"requestID":"req","method":method,"parameters":params});err!=nil{t.Fatal(err)}
        var r struct{Response map[string]any};if err:=decoder.Decode(&r);err!=nil{t.Fatal(err)}
        if r.Response["error"]!=nil{t.Fatal(method,r.Response["error"])};return r.Response
    }
    if err:=json.NewEncoder(writer).Encode(map[string]any{"version":1,"requestID":"ambiguous","method":"session.request","parameters":map[string]any{"resourceID":listed[0].ID}});err!=nil{t.Fatal(err)}
    var ambiguous struct{Response map[string]any}
    if err:=decoder.Decode(&ambiguous);err!=nil||ambiguous.Response["error"]!="invalid_scope"{t.Fatal("implicitly selected one of two active databases",err)}
    grant:=call("session.request",map[string]any{"resourceID":listed[0].ID,"scope":map[string]any{"database":alt.Database}})
    if grant["scope"].(map[string]any)["database"]!=alt.Database{t.Fatal("wrong lease database")}
    id:=grant["sessionID"]
    call("session.execute",map[string]any{"sessionID":id,"operation":"sql.query","sql":"SELECT 1"})
    call("session.revoke",map[string]any{"sessionID":id})
    run("","disconnect","pg_local")
    if owner.Accepting(){t.Fatal("still connected")}
    if active,err:=(database.Runtime{Store:s}).ActivePostgres(ctx,p);err!=nil||len(active)!=0{t.Fatal("disconnect left a database active",err)}
    if !strings.Contains(run("","profile","pg_local","--schema","public","--json"),"postgresql.pg_catalog"){t.Fatal("missing offline profile")}
}

func TestPostgresPickerHelper(t *testing.T){
    dir:=os.Getenv("JANUS_PG_PICKER_ROOT")
    if dir==""{t.Skip("PTY helper")}
    cmd,err:=New(Options{Store:store.Store{Root:dir}});if err!=nil{t.Fatal(err)}
    cmd.SetArgs([]string{"connect","pg_local"})
    if err=cmd.Execute();err!=nil{t.Fatal(err)}
}

func testPostgresPickerPTY(t *testing.T,root string){
    t.Helper()
    executable,err:=os.Executable();if err!=nil{t.Fatal(err)}
    script:=`import os,pty,subprocess,sys,fcntl,struct,termios,time,select
master,slave=pty.openpty()
fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',25,120,0,0))
env=dict(os.environ,JANUS_PG_PICKER_ROOT=sys.argv[2])
p=subprocess.Popen([sys.argv[1],'-test.run=^TestPostgresPickerHelper$'],stdin=slave,stdout=slave,stderr=slave,env=env)
output=b''
def wait_for(marker):
 global output
 deadline=time.monotonic()+6
 while marker not in output and time.monotonic()<deadline:
  if select.select([master],[],[],0.1)[0]: output+=os.read(master,65536)
  elif p.poll() is not None: break
 assert marker in output,(marker,output[-500:])
 output=output.partition(marker)[2]
try:
 wait_for(b'Select database')
 wait_for(b'janus_fixture_alt')
 os.write(master,b'/fixture_alt\r')
 wait_for(b'postgresql[janus_fixture_alt]>')
 os.write(master,b'SELECT current_database() AS db;\r')
 wait_for(b'| janus_fixture_alt |')
 os.write(master,b'\\q\r')
 wait_for(b'PASS')
 assert p.wait(timeout=4)==0
finally:
 if p.poll() is None: p.kill();p.wait()
 os.close(master);os.close(slave)
`
    if output,err:=exec.Command("python3","-c",script,executable,root).CombinedOutput();err!=nil{t.Fatalf("%v\n%s",err,output)}
}
