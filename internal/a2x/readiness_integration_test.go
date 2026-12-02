package a2x

import (
    "bufio"
    "context"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "testing"
    "time"
)
func TestAgenuxReadinessIntegration(t *testing.T){
    source:=os.Getenv("JANUS_AGENUX_SOURCE");if source==""{t.Skip("local cross-repository fixture")}
    root,err:=os.MkdirTemp("/private/tmp","jr-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
    cmd:=exec.CommandContext(ctx,"bun","../../scripts/fixtures/agenux-readiness.mjs",source,root)
    out,_:=cmd.StdoutPipe();cmd.Stderr=os.Stderr;if err=cmd.Start();err!=nil{t.Fatal(err)};defer func(){cmd.Process.Kill();cmd.Wait()}()
    if line,_:=bufio.NewReader(out).ReadString('\n');line!="READY\n"{t.Fatal("fixture not ready")}
    dial:=func()*Client{s,e:=net.Dial("unix",filepath.Join(root,"ready.sock"));if e!=nil{t.Fatal(e)};c,e:=New(s,nil,nil);if e!=nil{t.Fatal(e)};t.Cleanup(func(){c.Close()});if e=c.Initialize(ctx);e!=nil{t.Fatal(e)};return c}
    a:=dial();if a.Capabilities().TerminalMultiplex.ReadinessVersion!=1{t.Fatal("capability missing")}
    sid,err:=a.Open(ctx,"");if err!=nil{t.Fatal(err)}
    defer a.Call(ctx,"session.stop",map[string]string{"sessionId":sid},nil)
    if err=a.OpenTerminal(ctx,80,24);err!=nil{t.Fatal(err)}
    if err=a.WaitTerminalReady(ctx);err!=nil{t.Fatal(err)}
    b:=dial();if _,err=b.Open(ctx,sid);err!=nil{t.Fatal(err)}
    if err=b.OpenTerminalWithOptions(ctx,TerminalOptions{Mode:"view",Cols:80,Rows:24});err!=nil{t.Fatal(err)}
    if !b.Attachment().Ready||b.Attachment().RunID!=a.Attachment().RunID{t.Fatal("ready run not preserved")}
    if err=b.WaitTerminalReady(ctx);err!=nil{t.Fatal(err)}
}
