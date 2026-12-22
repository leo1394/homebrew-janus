package sessionserve

import (
    "context"
    "encoding/json"
    "io"
    "os"
    "path/filepath"
    "sync/atomic"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type fakeBackend struct{calls atomic.Int32;closed atomic.Bool;block bool;entered chan struct{}}
func(b *fakeBackend)Execute(ctx context.Context,e execution)(database.ReadResult,error){b.calls.Add(1);if b.block{close(b.entered);<-ctx.Done();return database.ReadResult{},ctx.Err()};return database.ReadResult{Rows:[][]*string{},RowCount:0},nil}
func(b *fakeBackend)Close(){b.closed.Store(true)}
type harness struct{s store.Store;p janus.Profile;b *fakeBackend;writer *io.PipeWriter;reader *io.PipeReader;decoder *json.Decoder;done chan error;cancel context.CancelFunc}
func newHarness(t *testing.T,b *fakeBackend,idle time.Duration)*harness{return databaseHarness(t,b,idle,"mysql")}
func socketTestDir(t *testing.T,prefix string)string{
    t.Helper()
    base,err:=filepath.EvalSymlinks("/tmp");if err!=nil{t.Fatal(err)}
    dir,err:=os.MkdirTemp(base,prefix);if err!=nil{t.Fatal(err)};t.Cleanup(func(){os.RemoveAll(dir)})
    return dir
}
func databaseHarness(t *testing.T,b *fakeBackend,idle time.Duration,provider string)*harness{
    t.Helper();dir:=socketTestDir(t,"jsql-")
    s:=store.Store{Root:dir};p,a,_,err:=s.PrepareDatabase(provider,"fixture","localhost",3306,"test","","verify");if err!=nil{t.Fatal(err)};p,err=s.RegisterDatabase(p,a);if err!=nil{t.Fatal(err)}
    input,writer:=io.Pipe();reader,output:=io.Pipe();ctx,cancel:=context.WithCancel(context.Background())
    h:=&harness{s:s,p:p,b:b,writer:writer,reader:reader,decoder:json.NewDecoder(reader),done:make(chan error,1),cancel:cancel}
    go func(){defer output.Close();h.done<-serveDatabase(provider,ctx,s,"",input,output,idle,func(context.Context,store.Account,janus.Profile,string,leaseRequest,time.Duration)(backend,error){return b,nil})}()
    t.Cleanup(func(){cancel();writer.Close();reader.Close()});return h
}
func(h *harness)send(t *testing.T,method string,p any){t.Helper();if err:=json.NewEncoder(h.writer).Encode(map[string]any{"version":1,"requestID":"test","method":method,"parameters":p});err!=nil{t.Fatal(err)}}
func(h *harness)read(t *testing.T)map[string]any{t.Helper();var r struct{Response map[string]any `json:"response"`};if err:=h.decoder.Decode(&r);err!=nil{t.Fatal(err)};return r.Response}
func(h *harness)open(t *testing.T)string{t.Helper();h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:scope{Database:"test",Operations:[]string{"sql.query","sql.inspect"}},Task:"fixture only"});r:=h.read(t);id,ok:=r["sessionID"].(string);if !ok{t.Fatal(r)};return id}
func(h *harness)ended(t *testing.T){t.Helper();select{case err:=<-h.done:if err!=nil{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("lease did not close")};if !h.b.closed.Load(){t.Fatal("backend not closed")}}
func TestSQLLeaseScopeAndConnectionBinding(t *testing.T){
    h:=newHarness(t,&fakeBackend{},time.Minute);id:=h.open(t)
    for _,e:=range []execution{{Session:"another-connection-id",Operation:"sql.query",SQL:"SELECT 1"},{Session:id,Operation:"sql.execute",SQL:"DELETE FROM orders"},{Session:id,Operation:"sql.query",SQL:"SELECT * FROM other.orders; DELETE FROM orders"}}{h.send(t,"session.execute",e);if h.read(t)["error"]==nil{t.Fatal("unauthorized SQL accepted")}}
    if h.b.calls.Load()!=0{t.Fatal("rejected SQL reached backend")}
    h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:"SELECT ?",Args:[]any{"fixture"}});if h.read(t)["result"]==nil{t.Fatal("query failed")}
    h.send(t,"session.revoke",map[string]string{"sessionID":id});if h.read(t)["revoked"]!=true{t.Fatal("revoke not acknowledged")};h.ended(t)
}
func TestSQLLeaseEOFAndControlRevokeCancelInFlight(t *testing.T){
    for _,control:=range []bool{false,true}{t.Run(map[bool]string{false:"EOF",true:"control"}[control],func(t *testing.T){
        b:=&fakeBackend{block:true,entered:make(chan struct{})};h:=newHarness(t,b,time.Minute);id:=h.open(t)
        h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:"SELECT 1"});<-b.entered
        if control{paths,_:=filepath.Glob(filepath.Join(h.s.Root,"mysql","*.sock"));if len(paths)!=1{t.Fatal("missing control socket")};c,err:=database.Dial(context.Background(),paths[0]);if err!=nil{t.Fatal(err)};defer c.Close();r,err:=c.Call(context.Background(),database.Request{Method:"list"});if err!=nil||len(r.Sessions)!=1{t.Fatal("control list failed",err)};_,err=c.Call(context.Background(),database.Request{Method:"revoke",SessionID:id});if err!=nil{t.Fatal("same-connection revoke failed",err)}}else{h.writer.Close()};h.ended(t)
    })}
}
func TestSQLLeaseIdleExpiry(t *testing.T){h:=newHarness(t,&fakeBackend{},20*time.Millisecond);h.open(t);h.ended(t)}
func TestSQLLeaseRevokeWhileBusy(t *testing.T){b:=&fakeBackend{block:true,entered:make(chan struct{})};h:=newHarness(t,b,time.Minute);id:=h.open(t);h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:"SELECT 1"});<-b.entered;h.send(t,"session.revoke",map[string]string{"sessionID":id});if h.read(t)["revoked"]!=true{t.Fatal("busy revoke failed")};h.ended(t)}
func TestSQLLeaseTimeoutAndInvalidScope(t *testing.T){
    b:=&fakeBackend{block:true,entered:make(chan struct{})};h:=newHarness(t,b,time.Minute)
    h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:scope{Database:"test",Operations:[]string{"sql.execute"}}});if h.read(t)["error"]!="invalid_scope"{t.Fatal("write scope accepted")}
    id:=h.open(t);h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:"SELECT 1",Timeout:10});if h.read(t)["error"]!="operation_timeout"{t.Fatal("timeout missing")};h.writer.Close();h.ended(t)
}

func TestSQLLeaseCannotUseAnotherLiveLease(t *testing.T){
    a:=newHarness(t,&fakeBackend{},time.Minute);aid:=a.open(t)
    b:=newHarness(t,&fakeBackend{},time.Minute);bid:=b.open(t)
    if aid==bid{t.Fatal("lease IDs collided")}
    b.send(t,"session.execute",execution{Session:aid,Operation:"sql.query",SQL:"SELECT 1"})
    if b.read(t)["error"]!="unknown_session"||b.b.calls.Load()!=0{t.Fatal("foreign live lease admitted")}
    a.writer.Close();b.writer.Close();a.ended(t);b.ended(t)
}
func TestSQLLeaseDeviceChangeRevokes(t *testing.T){
    h:=newHarness(t,&fakeBackend{},time.Minute);h.open(t)
    if err:=os.Remove(filepath.Join(h.s.Root,"devices.json"));err!=nil{t.Fatal(err)}
    h.ended(t)
}
func TestSQLLeaseBusyRejected(t *testing.T){
    b:=&fakeBackend{block:true,entered:make(chan struct{})};h:=newHarness(t,b,time.Minute);id:=h.open(t)
    e:=execution{Session:id,Operation:"sql.query",SQL:"SELECT 1"};h.send(t,"session.execute",e);<-b.entered
    h.send(t,"session.execute",e);if h.read(t)["error"]!="session_busy"||b.calls.Load()!=1{t.Fatal("concurrent operation admitted")}
    h.writer.Close();h.ended(t)
}

func TestSQLLeaseDefaultAllowsCrossDatabaseReads(t *testing.T){
    h:=newHarness(t,&fakeBackend{},time.Minute)
    h.send(t,"session.request",map[string]any{"resourceID":h.p.ID});r:=h.read(t)
    id,ok:=r["sessionID"].(string);if !ok{t.Fatal(r)}
    if r["scope"].(map[string]any)["readAccess"]!="all-accessible-databases"{t.Fatal("read scope not explicit")}
    for _,sql:=range []string{"SELECT * FROM first_db.tasks", "SELECT * FROM second_db.tasks"}{h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:sql});if h.read(t)["result"]==nil{t.Fatal("cross database read rejected")}}
    h.send(t,"session.execute",execution{Session:id,Operation:"sql.execute",SQL:"DELETE FROM first_db.tasks"});if h.read(t)["error"]!="scope_denied"{t.Fatal("write admitted")}
    h.writer.Close();h.ended(t)
}

func TestWriteLeaseRequiresDatabaseAndExplicitOperations(t *testing.T){
    h:=newHarness(t,&fakeBackend{},time.Minute)
    for _,s:=range []scope{{Operations:[]string{"sql.update"}},{Access:"read",Database:"test",Operations:[]string{"sql.query","sql.update"}}}{h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:s});if h.read(t)["error"]!="invalid_scope"{t.Fatal("ambiguous write scope admitted")}}
    h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:scope{Database:"test",Operations:[]string{"sql.update"}}});r:=h.read(t);id,ok:=r["sessionID"].(string);if !ok{t.Fatal(r)}
    for _,e:=range []execution{{Session:id,Operation:"sql.unsupported",SQL:"DELETE FROM tasks WHERE id = ?",Args:[]any{"x"}},{Session:id,Operation:"sql.update",SQL:"UPDATE other.tasks SET status = ? WHERE id = ?",Args:[]any{"x","y"}}}{h.send(t,"session.execute",e);if h.read(t)["error"]==nil{t.Fatal("scope escaped")}}
    h.send(t,"session.execute",execution{Session:id,Operation:"sql.update",SQL:"UPDATE tasks SET status = ? WHERE id = ?",Args:[]any{"x","y"}});if h.read(t)["result"]==nil{t.Fatal("approved write rejected")}
    h.writer.Close();h.ended(t)
}

func TestWriteScopeIncludesAlterWithoutAnotherApproval(t *testing.T){
    h:=newHarness(t,&fakeBackend{},time.Minute);id:=h.open(t)
    e:=execution{Session:id,Operation:"sql.alter",SQL:"ALTER TABLE tasks ADD COLUMN note TEXT"}
    h.send(t,"session.execute",e);if h.read(t)["error"]!="scope_denied"{t.Fatal("read lease allowed DDL")};h.writer.Close();h.ended(t)
    w:=newHarness(t,&fakeBackend{},time.Minute)
    w.send(t,"session.request",leaseRequest{Resource:w.p.ID,Scope:scope{Access:"write",Database:"test"}});r:=w.read(t);id,ok:=r["sessionID"].(string);if !ok{t.Fatal(r)}
    if r["scope"].(map[string]any)["access"]!="write"{t.Fatal("write mode missing")}
    e.Session=id;w.send(t,"session.execute",e);if w.read(t)["result"]==nil{t.Fatal("approved write scope did not include DDL")}
    w.send(t,"session.execute",execution{Session:id,Operation:"sql.update",SQL:"UPDATE tasks SET status = ? WHERE id = ?",Args:[]any{"done","x"}});if w.read(t)["result"]==nil{t.Fatal("same grant did not include DML")}
    e.SQL="ALTER TABLE other.tasks DROP COLUMN note";w.send(t,"session.execute",e);if w.read(t)["error"]!="sql_not_supported"{t.Fatal("DDL database scope escaped")}
    w.writer.Close();w.ended(t)
}
