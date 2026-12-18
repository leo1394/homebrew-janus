package cli

import (
    "bytes"
    "context"
    "database/sql"
    "database/sql/driver"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Exercise the real CLI and owner protocol with no network or Keychain.
type instanceConnector struct{}
func(instanceConnector)Connect(context.Context)(driver.Conn,error){return &instanceConn{},nil}
func(instanceConnector)Driver()driver.Driver{return nil}
type instanceConn struct{current string}
func(*instanceConn)Prepare(string)(driver.Stmt,error){return nil,errors.New("unexpected prepare")}
func(*instanceConn)Close()error{return nil}
func(*instanceConn)Begin()(driver.Tx,error){return nil,errors.New("unexpected transaction")}
func(c *instanceConn)ExecContext(_ context.Context,q string,_ []driver.NamedValue)(driver.Result,error){
    switch q{
    case "USE `app`":c.current="app"
    case "USE `sales``db`":c.current="sales`db"
    default:return nil,errors.New("synthetic private server error")
    }
    return driver.RowsAffected(0),nil
}
type instanceRows struct{values []string}
func(*instanceRows)Columns()[]string{return []string{"value"}}
func(*instanceRows)Close()error{return nil}
func(r *instanceRows)Next(dest []driver.Value)error{if len(r.values)==0{return io.EOF};dest[0]=r.values[0];r.values=r.values[1:];return nil}
func(c *instanceConn)QueryContext(_ context.Context,q string,_ []driver.NamedValue)(driver.Rows,error){
    values:=[]string{c.current}
    switch strings.TrimSpace(q){
    case "USE inventory;","-- switch\n/* scope */ USE inventory;":c.current="inventory";values=nil
    case "SHOW DATABASES":values=[]string{"app","inventory","sales`db"}
    case "SHOW GRANTS":values=[]string{"GRANT SELECT ON *.* TO 'synthetic'@'%'"}
    case "SELECT DATABASE()","SELECT DATABASE();":
    default:values=nil
    }
    return &instanceRows{values},nil
}

func TestMySQLInstanceOwner(t *testing.T){
    root,err:=os.MkdirTemp("/private/tmp","janusmy-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    s:=store.Store{Root:root}
    p,a,_,err:=s.PrepareMySQL("reader","db.example",3306,"app","","auto");if err!=nil{t.Fatal(err)}
    if _,err=s.RegisterMySQL(p,a);err!=nil{t.Fatal(err)}
    if err=s.Rename(p.ID,"warehouse");err!=nil{t.Fatal(err)}
    p,err=s.Get(p.ID);if err!=nil||p.Database!=""{t.Fatal("unexpected stored database",err)}
    legacy:=p;legacy.Database="analytics";legacy.ID="database:e4066a61-7777-4444-8888-a10000000000";legacy.Name="old analytics"
    if err=s.Save([]janus.Profile{p,legacy});err!=nil{t.Fatal(err)}
    path:=filepath.Join(root,"mysql","instance.sock")
    if err=store.SecureDir(filepath.Dir(path));err!=nil{t.Fatal(err)}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)}
    if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
    db:=sql.OpenDB(instanceConnector{});db.SetMaxIdleConns(0)
    owner:=database.NewDeviceSessions(db,p)
    ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1)
    go func(){done<-database.Serve(ctx,listener,owner)}()
    defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
    run:=func(input string,args ...string)(string,error){
        cmd,err:=New(Options{Store:s});if err!=nil{t.Fatal(err)}
        var buf bytes.Buffer;cmd.SetOut(&buf);cmd.SetErr(&buf);cmd.SetIn(strings.NewReader(input));cmd.SetArgs(args)
        err=cmd.ExecuteContext(ctx);return buf.String(),err
    }
    for _,flag:=range []string{"-d","--database"}{
        out,err:=run("","spawn","mysql","reader@db.example",flag,"sales`db","--no-client")
        if err!=nil||!strings.Contains(out,"device reused"){t.Fatal("spawn",err,out)}
    }
    if out,err:=run("","spawn","mysql","reader@db.example","-d","missing","--no-client");err==nil||strings.Contains(out+err.Error(),"synthetic private"){t.Fatal("missing database accepted or leaked")}
    out,err:=run("SELECT DATABASE();\nUSE inventory;\nSELECT DATABASE();\n\\q\n","connect",p.Name,"-d","app")
    if err!=nil||!strings.Contains(out,"app")||!strings.Contains(out,"inventory"){t.Fatal("connect -d and USE",err,out)}
    out,err=run("SELECT DATABASE();\n\\q\n","connect",displayID(legacy.ID),"-d","app")
    if err!=nil||!strings.Contains(out,"app"){t.Fatal("old device ID did not resolve",err)}
    if out,err=run("","profile",legacy.Name,"--json");err!=nil||!strings.Contains(out,p.ID){t.Fatal("old name did not resolve to the instance",err)}
    selected:=p;selected.Database="app"
    first,id,err:=openMySQLClient(ctx,selected,path);if err!=nil{t.Fatal(err)};defer first.Close()
    second,id2,err:=openMySQLClient(ctx,p,path);if err!=nil{t.Fatal(err)};defer second.Close()
    if _,err=first.Call(ctx,database.Request{Method:"query",SessionID:id,SQL:"-- switch\n/* scope */ USE inventory;"});err!=nil{t.Fatal(err)}
    reply,err:=second.Call(ctx,database.Request{Method:"query",SessionID:id2,SQL:"SELECT DATABASE()"})
    if err!=nil||reply.Result==nil||*reply.Result.Rows[0][0]!=""{t.Fatal("session database leaked",err)}
    result,err:=run("","session","list");var sessions []database.SessionInfo
    if err!=nil||json.Unmarshal([]byte(result),&sessions)!=nil{t.Fatal("session list",err)}
    var found bool
    for _,v:=range sessions{if v.ID==id&&v.Database=="inventory"&&v.DeviceID==p.ID{found=true}}
    if !found{t.Fatal("session database not updated")}
    out,err=run("","profile",p.Name,"--refresh","--json")
    var summary struct{Instance databaseInstance}
    if err!=nil||json.Unmarshal([]byte(out),&summary)!=nil||len(summary.Instance.Databases)!=3{t.Fatal("profile",err)}
    entry:=summary.Instance.Databases[1]
    if strings.Contains(out,"synthetic")||entry.Access!="read-only"||entry.Name!="inventory"||entry.Connected==nil||!*entry.Connected{t.Fatal("missing active database")}
    out,err=run("","profile",p.Name,"--json")
    if err!=nil||strings.Contains(out,"\"connected\":"){t.Fatal("offline profile claimed live state",err)}
    if rows,err:=s.List();err!=nil||len(rows)!=1||rows[0]!=p{t.Fatal("session mutated saved instance",err)}
}
