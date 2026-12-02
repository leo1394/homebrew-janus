package a2x

import (
    "context"
    "encoding/json"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
    "time"
)

// Opt-in cross-repository test uses only a synthetic local PTY, never a real
// provider account, SSH endpoint, registry or installed service.
func TestManagedAgenuxIntegration(t *testing.T){
    source:=os.Getenv("JANUS_AGENUX_SOURCE");if source==""{t.Skip("set JANUS_AGENUX_SOURCE for local cross-repository integration")}
    bun,err:=exec.LookPath("bun");if err!=nil{t.Fatal(err)}
    root,err:=os.MkdirTemp("/private/tmp","jm-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
    proc:=exec.CommandContext(ctx,bun,filepath.Join(source,"tests","managed-fixture.mjs"),root);stdout,err:=proc.StdoutPipe();if err!=nil{t.Fatal(err)};proc.Stderr=os.Stderr
    if err=proc.Start();err!=nil{t.Fatal(err)};defer func(){proc.Process.Kill();proc.Wait()}()
    decoder:=json.NewDecoder(stdout);for n:=0;n<2;n++{var ready struct{Socket string};if err:=decoder.Decode(&ready);err!=nil||ready.Socket==""{t.Fatal("fixture startup",err)}}
    connect:=func(principal string)*Client{stream,err:=net.Dial("unix",filepath.Join(root,principal+".sock"));if err!=nil{t.Fatal(err)};c,err:=New(stream,nil,nil);if err!=nil{t.Fatal(err)};t.Cleanup(func(){c.Close()});if err=c.Initialize(ctx);err!=nil{t.Fatal(err)};return c}
    owner:=connect("owner");viewer:=connect("owner");other:=connect("other")
    id:="00000000-0000-4000-8000-000000000002"
    if _,err=owner.Open(ctx,id);err!=nil{t.Fatal(err)}
    if sessions,err:=other.Sessions(ctx);err!=nil||len(sessions)!=0{t.Fatal("cross-principal list",err)}
    if _,err=other.Open(ctx,id);err==nil{t.Fatal("cross-principal resume accepted")}
    if err=other.Call(ctx,"session.stop",map[string]string{"sessionId":id},nil);err==nil{t.Fatal("cross-principal stop accepted")}
    ownerEvents,_:=owner.TerminalEvents();if err=owner.OpenTerminal(ctx,80,24);err!=nil{t.Fatal(err)}
    if _,err=viewer.Open(ctx,id);err!=nil{t.Fatal(err)};viewerEvents,_:=viewer.TerminalEvents();if err=viewer.OpenTerminal(ctx,90,30);err!=nil{t.Fatal(err)}
    runID:=owner.Attachment().RunID;if runID==""||viewer.Attachment().RunID!=runID{t.Fatal("attachment run mismatch")}
    if viewer.CanControl(){t.Fatal("second client stole control")};if viewer.TerminalResize(120,40)==nil{t.Fatal("viewer resized")}
    if err=viewer.AcquireTerminal(ctx,true);err!=nil{t.Fatal(err)}
    await:=func(events <-chan TerminalEvent,match func(TerminalEvent)bool){for{select{case e:=<-events:if e.ControlChanged&&e.RunID!=runID{t.Fatalf("control.changed runId %q differs from terminal.open %q",e.RunID,runID)};if match(e){return};case <-ctx.Done():t.Fatal("event timed out")}}}
    await(ownerEvents,func(e TerminalEvent)bool{return e.ControlChanged&&e.ControllerAttachmentID==viewer.Attachment().AttachmentID})
    if owner.CanControl(){t.Fatal("old control retained")}
    a:=owner.Attachment()
    if err=owner.Call(ctx,"terminal.input",map[string]any{"sessionId":id,"attachmentId":a.AttachmentID,"epoch":a.Epoch-1,"data":"eA=="},nil);err==nil{t.Fatal("stale epoch accepted remotely")}
    if err=owner.Call(ctx,"terminal.resize",map[string]any{"sessionId":id,"attachmentId":a.AttachmentID,"epoch":a.Epoch,"cols":120,"rows":40},nil);err==nil{t.Fatal("viewer resized remotely")}

    if err=viewer.TerminalInput([]byte("sample\n"));err!=nil{t.Fatal(err)}
    await(viewerEvents,func(e TerminalEvent)bool{return strings.Contains(string(e.Data),"reply:sample")})
    replay,err:=viewer.ReadTerminal(ctx,0);if err!=nil||len(replay.Frames)==0||replay.RunID==""{t.Fatal("missing replay",err)}
    if caps:=viewer.Capabilities();caps.TerminalMultiplex==nil||caps.TerminalMultiplex.GeometryVersion!=1{t.Fatal("geometry capability missing")}
    if err=viewer.TerminalResize(100,35);err!=nil{t.Fatal(err)}
    var resizeSeq uint64
    await(viewerEvents,func(e TerminalEvent)bool{if e.Cols==100&&e.Rows==35&&len(e.Data)==0&&!e.ControlChanged&&!e.Exit{resizeSeq=e.Seq;return true};return false})
    geometryReplay,err:=viewer.ReadTerminal(ctx,resizeSeq-1);if err!=nil{t.Fatal(err)}
    if len(geometryReplay.Frames)==0||geometryReplay.Frames[0].Seq!=resizeSeq||geometryReplay.Frames[0].Data!=""||geometryReplay.Frames[0].Cols!=100||geometryReplay.Frames[0].Rows!=35{t.Fatal("resize replay order lost",geometryReplay)}
    epoch:=owner.Attachment().Epoch
    if err=viewer.DetachTerminal(ctx);err!=nil{t.Fatal(err)}
    await(ownerEvents,func(e TerminalEvent)bool{return e.ControlChanged&&e.Epoch>epoch&&e.ControllerAttachmentID==""})
    if err=owner.AcquireTerminal(ctx,false);err!=nil{t.Fatal(err)}
    if err=owner.Call(ctx,"session.stop",map[string]string{"sessionId":id},nil);err!=nil{t.Fatal(err)}
    await(ownerEvents,func(e TerminalEvent)bool{return e.Exit})
}
