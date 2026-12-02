package a2x

import (
    "context"
    "encoding/json"
    "net"
    "testing"
    "time"
)
func TestMultiplexEarlyEventsAndEpochGating(t *testing.T){
    local,remote:=net.Pipe();c,_:=New(local,nil,nil);defer c.Close();defer remote.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
    c.session="s";c.capabilities=Capabilities{Terminal:true,TerminalMultiplex:&TerminalMultiplex{Version:1}}
    events,_:=c.TerminalEvents();done:=make(chan error,1)
    go func(){
        dec:=json.NewDecoder(remote);enc:=json.NewEncoder(remote)
        reply:=func(m message,result string)error{return enc.Encode(message{Version:"2.0",ID:m.ID,Result:json.RawMessage(result)})}
        var m message;if err:=dec.Decode(&m);err!=nil{done<-err;return}
        if m.Method!="terminal.open"{t.Error(m.Method)}
        enc.Encode(message{Version:"2.0",Method:"terminal.data",Params:json.RawMessage(`{"sessionId":"s","seq":1,"data":"YQ=="}`)})
        enc.Encode(message{Version:"2.0",Method:"terminal.control.changed",Params:json.RawMessage(`{"sessionId":"s","epoch":2,"controllerAttachmentId":"other"}`)})
        reply(m,`{"attachmentId":"mine","role":"control","epoch":1,"firstSeq":1,"lastSeq":1}`)
        if err:=dec.Decode(&m);err!=nil{done<-err;return};if m.Method!="terminal.control.acquire"{t.Error("viewer sent input/resize",m.Method)}
        var params struct{ExpectedEpoch uint64;Takeover bool};json.Unmarshal(m.Params,&params);if params.ExpectedEpoch!=2||!params.Takeover{t.Error(params)}
        reply(m,`{"attachmentId":"mine","role":"control","epoch":3}`)
        if err:=dec.Decode(&m);err!=nil{done<-err;return};if m.Method!="terminal.input"{t.Error(m.Method)}
        var input struct{AttachmentID string;Epoch uint64};json.Unmarshal(m.Params,&input);if input.AttachmentID!="mine"||input.Epoch!=3{t.Error(input)}
        done<-nil
    }()
    if err:=c.OpenTerminal(ctx,80,24);err!=nil{t.Fatal(err)}
    if c.CanControl(){t.Fatal("stale open overwrote control change")}
    if c.TerminalInput([]byte("x"))==nil||c.TerminalResize(90,30)==nil{t.Fatal("viewer accepted")}
    if event:=<-events;event.Seq!=1||string(event.Data)!="a"{t.Fatal(event)}
    if err:=c.AcquireTerminal(ctx,true);err!=nil{t.Fatal(err)}
    if c.TerminalInputEpoch([]byte("old"),2)==nil{t.Fatal("old buffered input reused new control epoch")}
    if err:=c.TerminalInput([]byte("x"));err!=nil{t.Fatal(err)}
    if err:=<-done;err!=nil{t.Fatal(err)}
}
func TestLegacyTerminalOpenDoesNotSendMultiplexFields(t *testing.T){
    local,remote:=net.Pipe();c,_:=New(local,nil,nil);defer c.Close();defer remote.Close();c.session="s";c.capabilities=Capabilities{Terminal:true}
    go func(){var m message;json.NewDecoder(remote).Decode(&m);var p map[string]any;json.Unmarshal(m.Params,&p);if _,ok:=p["mode"];ok{t.Error("legacy mode sent")};json.NewEncoder(remote).Encode(message{Version:"2.0",ID:m.ID,Result:json.RawMessage(`{}`)})}()
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel();if err:=c.OpenTerminalWithOptions(ctx,TerminalOptions{Mode:"view",Cols:80,Rows:24});err!=nil{t.Fatal(err)}
}

func TestTerminalExitClearsRunControlEpoch(t *testing.T){
    local,remote:=net.Pipe();c,_:=New(local,nil,nil);defer c.Close();defer remote.Close()
    c.session="s";c.terminal=make(chan TerminalEvent,2);c.attachment=TerminalAttachment{AttachmentID:"mine",RunID:"current",Role:"control",Epoch:9};c.controlEpoch=9
    if err:=c.receiveTerminal(message{Method:"terminal.exit",Params:json.RawMessage(`{"sessionId":"s","runId":"old","code":0}`)});err!=nil{t.Fatal(err)}
    if c.Attachment().Epoch!=9{t.Fatal("old run exit changed current control")}
    if err:=c.receiveTerminal(message{Method:"terminal.exit",Params:json.RawMessage(`{"sessionId":"s","runId":"current","code":0}`)});err!=nil{t.Fatal(err)}
    if c.Attachment().Epoch!=0||c.controlEpoch!=0{t.Fatal("new run would inherit old epoch")}
}

func TestControlChangesCannotCrossRunBoundary(t *testing.T){
    local,remote:=net.Pipe();c,_:=New(local,nil,nil);defer c.Close();defer remote.Close()
    c.session="s";c.terminal=make(chan TerminalEvent,3);c.attachment=TerminalAttachment{AttachmentID:"mine",RunID:"current",Role:"control",Epoch:2}
    for _,run:=range []string{"old",""}{
        params,_:=json.Marshal(map[string]any{"sessionId":"s","runId":run,"epoch":99,"controllerAttachmentId":"other"})
        if err:=c.receiveTerminal(message{Method:"terminal.control.changed",Params:params});err!=nil{t.Fatal(err)}
        if c.Attachment().Epoch!=2||c.Attachment().Role!="control"||len(c.terminal)!=0{t.Fatal("foreign/missing run changed control")}
    }
    if err:=c.receiveTerminal(message{Method:"terminal.control.changed",Params:json.RawMessage(`{"sessionId":"s","runId":"current","epoch":3,"controllerAttachmentId":"other"}`)});err!=nil{t.Fatal(err)}
    if c.Attachment().Role!="view"||(<-c.terminal).RunID!="current"{t.Fatal("matching run event lost")}
}

func TestTakeoverPolicyAndStaleNoRetry(t *testing.T){
    for _,policy:=range []string{"","direct","approval","future"}{
        local,remote:=net.Pipe();c,_:=New(local,nil,nil)
        c.capabilities=Capabilities{Terminal:true,TerminalMultiplex:&TerminalMultiplex{Version:1,TakeoverPolicy:policy}};c.session="s";c.attachment=TerminalAttachment{AttachmentID:"a",Role:"view",Epoch:3}
        ctx,cancel:=context.WithTimeout(context.Background(),time.Second)
        if policy=="approval"||policy=="future"{
            if err:=c.AcquireTerminal(ctx,true);err==nil{t.Fatal("unsupported policy accepted")}
            remote.SetReadDeadline(time.Now().Add(20*time.Millisecond));var b [1]byte;if n,_:=remote.Read(b[:]);n!=0{t.Fatal("unsupported policy sent request")}
        }else{
            done:=make(chan bool,1)
            go func(){var m message;json.NewDecoder(remote).Decode(&m);json.NewEncoder(remote).Encode(message{Version:"2.0",ID:m.ID,Error:&rpcError{Code:-32000,Message:"STALE_CONTROL"}});remote.SetReadDeadline(time.Now().Add(30*time.Millisecond));var b [1]byte;n,_:=remote.Read(b[:]);done<-n==0}()
            if err:=c.AcquireTerminal(ctx,true);err==nil{t.Fatal("stale accepted")};if !<-done{t.Fatal("stale automatically retried")}
        }
        cancel();c.Close();remote.Close()
    }
}
// A concurrent write failure can cancel the client after the reader has decoded
// the final exit. Preserve that authoritative event for the terminal drain.
func TestDecodedTerminalExitSurvivesConcurrentClose(t *testing.T){
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    c:=&Client{ctx:ctx,session:"s",terminal:make(chan TerminalEvent,1)}
    for i:=0;i<100;i++{
        if err:=c.receiveTerminal(message{Method:"terminal.exit",Params:json.RawMessage(`{"sessionId":"s","code":0}`)});err!=nil{t.Fatal("decoded exit discarded",err)}
        if event:=<-c.terminal;!event.Exit||event.Code!=0{t.Fatal(event)}
    }
}
