package database

import (
    "context"
    "database/sql"
    "net"
    "os"
    "path/filepath"
    "testing"
    "time"
)

func TestConnectedReadProtocolCannotWriteOrBorrowID(t *testing.T){
    dir,err:=os.MkdirTemp("/private/tmp","jread-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
    path:=filepath.Join(dir,"owner.sock");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)};if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
    f:=&readFixture{kind:"BASE TABLE",rowCount:1};sessions:=NewSessions(sql.OpenDB(readConnector{f}),"database:test")
    ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1);go func(){done<-Serve(ctx,listener,sessions)}();defer func(){cancel();<-done}()
    a,err:=Dial(ctx,path);if err!=nil{t.Fatal(err)};defer a.Close();b,err:=Dial(ctx,path);if err!=nil{t.Fatal(err)};defer b.Close()
    opened,err:=a.Call(ctx,Request{Method:"read-open"});if err!=nil||opened.Session==nil||opened.ReadAccessVersion!=1{t.Fatal("connected read open failed",err)};id:=opened.Session.ID
    if _,err=a.Call(ctx,Request{Method:"query",SessionID:id,SQL:"DELETE FROM tasks"});err==nil||len(f.queries)!=0{t.Fatal("read session used interactive write endpoint")}
    q:=Request{Method:"read",SessionID:id,Operation:"sql.query",SQL:"SELECT * FROM app.tasks",MaxRows:1000,Timeout:1000}
    if _,err=b.Call(ctx,q);err==nil||len(f.queries)!=0{t.Fatal("another connection borrowed read session")}
    r,err:=a.Call(ctx,q);if err!=nil||r.ReadResult==nil||r.ReadResult.RowCount!=1||!f.readOnly||!f.rolledBack{t.Fatal("connected read failed",err)}
    q.SQL="SELECT * FROM other.tasks";if _,err=a.Call(ctx,q);err!=nil{t.Fatal("cross database read failed",err)}
    if _,err=b.Call(ctx,Request{Method:"disconnect"});err!=nil{t.Fatal(err)}
    if _,err=a.Call(ctx,q);err==nil{t.Fatal("disconnect left read authorization alive")}
    if _,err=a.Call(ctx,Request{Method:"read-open"});err==nil{t.Fatal("disconnected owner opened new read session")}
}
func TestReadSessionRevocationAndIdleExpiry(t *testing.T){
    f:=&readFixture{kind:"BASE TABLE"};s:=NewSessions(sql.OpenDB(readConnector{f}),"test");defer s.Shutdown()
    a,err:=s.OpenRead(context.Background());if err!=nil{t.Fatal(err)}
    s.Expire(time.Now().Add(time.Second));if s.CheckRead(a.ID,false)==nil{t.Fatal("expired read lease survived")}
    a,err=s.OpenRead(context.Background());if err!=nil{t.Fatal(err)}
    s.authorize=func()error{return context.Canceled};if s.CheckRead(a.ID,false)==nil{t.Fatal("account revocation ignored")}
}

func TestReadEOFImmediatelyCancelsInFlightQuery(t *testing.T){
    dir,err:=os.MkdirTemp("/private/tmp","jreof-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
    path:=filepath.Join(dir,"owner.sock");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)};if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
    f:=&readFixture{entered:make(chan struct{}),stopped:make(chan struct{})};sessions:=NewSessions(sql.OpenDB(readConnector{f}),"test")
    ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1);go func(){done<-Serve(ctx,listener,sessions)}();defer func(){cancel();<-done}()
    c,err:=Dial(ctx,path);if err!=nil{t.Fatal(err)}
    opened,err:=c.Call(ctx,Request{Method:"read-open"});if err!=nil{t.Fatal(err)}
    queryDone:=make(chan error,1);go func(){_,err:=c.Call(ctx,Request{Method:"read",SessionID:opened.Session.ID,Operation:"sql.query",SQL:"SELECT 1",MaxRows:10,Timeout:60000});queryDone<-err}()
    select{case <-f.entered:case <-time.After(time.Second):t.Fatal("query not started")}
    c.Close()
    select{case <-f.stopped:case <-time.After(time.Second):t.Fatal("EOF did not cancel driver query")}
    if err=<-queryDone;err==nil{t.Fatal("closed connection reported success")}
}
