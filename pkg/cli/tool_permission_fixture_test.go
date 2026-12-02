package cli

import (
    "context"
    "errors"
    "sync"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

// Acceptance-only tool: no filesystem/network operations; never retains arguments.
type permissionToolGate struct {
    mu sync.Mutex
    calls int
    entered chan struct{}
    release chan struct{}
}
func newPermissionToolGate()*permissionToolGate{return &permissionToolGate{entered:make(chan struct{},1),release:make(chan struct{})}}
func(g *permissionToolGate)shared()a2x.SharedTool{
    return a2x.SharedTool{Tool:a2x.Tool{Name:"janus_accept_gate",Description:"Acceptance-only no-op; returns a fixed marker after the test coordinator releases it.",InputSchema:[]byte(`{"type":"object","properties":{},"additionalProperties":false}`)},Call:func(ctx context.Context,_ a2x.ToolCall)(a2x.ToolResult,error){
        g.mu.Lock();g.calls++;n:=g.calls;g.mu.Unlock()
        if n!=1{return a2x.ToolResult{},errors.New("fixture permits exactly one invocation")}
        g.entered<-struct{}{}
        timer:=time.NewTimer(90*time.Second);defer timer.Stop()
        select{case <-ctx.Done():return a2x.ToolResult{},ctx.Err();case <-timer.C:return a2x.ToolResult{},errors.New("fixture gate expired");case <-g.release:return a2x.ToolResult{Content:[]a2x.Content{{Type:"text",Text:"JANUS_ACCEPT_GATE_OK"}}},nil}
    }}
}
func TestPermissionToolGateReleaseAndCancel(t *testing.T){
    for _,cancelCall:=range []bool{false,true}{
        g:=newPermissionToolGate();ctx,cancel:=context.WithCancel(context.Background())
        done:=make(chan error,1)
        go func(){_,err:=g.shared().Call(ctx,a2x.ToolCall{});done<-err}()
        select{case <-g.entered:case <-time.After(time.Second):t.Fatal("tool not entered")}
        if cancelCall{cancel()}else{close(g.release)}
        select{case err:=<-done:if (err!=nil)!=cancelCall{t.Fatal("unexpected result",err)};case <-time.After(time.Second):t.Fatal("gate failed to finish")}
        cancel()
        if _,err:=g.shared().Call(context.Background(),a2x.ToolCall{});err==nil{t.Fatal("duplicate call accepted")}
    }
}
