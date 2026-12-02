package a2x

import (
    "context"
    "encoding/json"
    "net"
    "testing"
    "time"
)
func TestTerminalReadyEarlyAndRunIsolation(t *testing.T){
    c:=&Client{session:"s",capabilities:Capabilities{TerminalMultiplex:&TerminalMultiplex{Version:1,ReadinessVersion:1}},done:make(chan struct{})}
    notify:=func(session,run string){data,_:=json.Marshal(map[string]string{"sessionId":session,"runId":run});if err:=c.receiveTerminal(message{Method:"terminal.ready",Params:data});err!=nil{t.Fatal(err)}}
    notify("other","r");if len(c.terminalReadyRuns)!=0{t.Fatal("foreign session cached")}
    notify("s","r");if !c.terminalReadyRuns["s\x00r"]{t.Fatal("early ready lost")}
    c.attachment=TerminalAttachment{RunID:"new"}
    notify("s","r");if c.attachment.Ready{t.Fatal("old run accepted")}
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Millisecond);defer cancel()
    if c.WaitTerminalReady(ctx)==nil{t.Fatal("unknown readiness accepted")}
    notify("s","new");if err:=c.WaitTerminalReady(context.Background());err!=nil{t.Fatal(err)}
}
func TestTerminalReadyRequiresCapability(t *testing.T){
    c:=&Client{capabilities:Capabilities{TerminalMultiplex:&TerminalMultiplex{Version:1}},attachment:TerminalAttachment{RunID:"r",Ready:true}}
    if c.WaitTerminalReady(context.Background())==nil{t.Fatal("legacy readiness invented")}
}

func TestTerminalReadyOpenResponseAndEarlyNotification(t *testing.T){
    for _,early:=range []bool{false,true}{
        local,remote:=net.Pipe();c,_:=New(local,nil,nil)
        c.session="s";c.capabilities=Capabilities{Terminal:true,TerminalMultiplex:&TerminalMultiplex{Version:1,ReadinessVersion:1}}
        ctx,cancel:=context.WithTimeout(context.Background(),time.Second)
        done:=make(chan error,1)
        go func(){
            dec:=json.NewDecoder(remote);enc:=json.NewEncoder(remote);var m message
            if err:=dec.Decode(&m);err!=nil{done<-err;return}
            if early{if err:=enc.Encode(message{Version:"2.0",Method:"terminal.ready",Params:json.RawMessage(`{"sessionId":"s","runId":"r"}`)});err!=nil{done<-err;return}}
            result,_:=json.Marshal(TerminalAttachment{RunID:"r",AttachmentID:"a",Role:"control",Ready:!early})
            done<-enc.Encode(message{Version:"2.0",ID:m.ID,Result:result})
        }()
        if err:=c.OpenTerminal(ctx,80,24);err!=nil{t.Fatal(err)}
        if err:=c.WaitTerminalReady(ctx);err!=nil{t.Fatal(err)}
        if err:=<-done;err!=nil{t.Fatal(err)}
        cancel();c.Close();remote.Close()
    }
}
