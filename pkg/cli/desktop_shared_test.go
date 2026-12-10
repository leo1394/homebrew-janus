package cli

import (
    "context"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

func TestDesktopSharedToolTurnBoundary(t *testing.T){
    executions:=0
    tools:=[]a2x.SharedTool{{Tool:a2x.Tool{Name:"fixture"},Call:func(context.Context,a2x.ToolCall)(a2x.ToolResult,error){executions++;return a2x.ToolResult{},nil}}}
    var events []string
    gate:=newSharedTurn(tools,func(value any)error{
        e:=value.(map[string]any);if e["toolId"]!="rid"||e["requestId"]!="send-id"||e["session"]!="selected"{t.Fatal(e)}
        events=append(events,e["event"].(string));return nil
    })
    call:=a2x.ToolCall{SessionID:"selected",Name:"fixture",RequestID:"rid"}
    if _,err:=tools[0].Call(context.Background(),call);err==nil{t.Fatal("idle tool executed")}
    gate.context=context.Background();gate.request="send-id";gate.session="another"
    if _,err:=tools[0].Call(context.Background(),call);err==nil{t.Fatal("foreign tool executed")}
    gate.session="selected"
    if _,err:=tools[0].Call(context.Background(),call);err!=nil{t.Fatal(err)}
    if executions!=1||len(events)!=2||events[0]!="tool.started"||events[1]!="tool.completed"{t.Fatal(executions,events)}
}

func TestDesktopStopRevokesActiveAndFutureCalls(t *testing.T){
    started:=make(chan struct{})
    tools:=[]a2x.SharedTool{{Call:func(ctx context.Context,call a2x.ToolCall)(a2x.ToolResult,error){
        close(started);<-ctx.Done();return a2x.ToolResult{},ctx.Err()
    }}}
    gate:=newSharedTurn(tools,func(any)error{return nil})
    gate.session="session";gate.request="send";gate.context,gate.revoke=context.WithCancel(context.Background())
    call:=a2x.ToolCall{SessionID:"session",Name:"fixture"}
    done:=make(chan error,1)
    go func(){_,err:=tools[0].Call(context.Background(),call);done<-err}()
    <-started;gate.stop()
    if err:=<-done;err!=context.Canceled{t.Fatal(err)}
    if _,err:=tools[0].Call(context.Background(),call);err==nil{t.Fatal("revoked tool executed")}
}
