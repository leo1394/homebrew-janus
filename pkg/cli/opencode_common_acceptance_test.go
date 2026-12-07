package cli

import (
    "context"
    "encoding/json"
    "os"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/ssh"
)

// Explicit normal-MFA acceptance; one request only. Failure preserves the SID.
func TestOpenCodeNativeCancellationAcceptance(t *testing.T){
    if os.Getenv("JANUS_OC_CANCEL_ACCEPT")!="1"{t.Skip("explicit native approval required")}
    required:=func(key string)string{t.Helper();value:=os.Getenv("JANUS_OC_CANCEL_"+key);if value==""{t.Fatalf("JANUS_OC_CANCEL_%s is required",key)};return value}
    profileID,host,user:=required("PROFILE_ID"),required("HOST"),required("USER")
    instanceName,instanceID,principalID:=required("INSTANCE_NAME"),required("INSTANCE_ID"),required("PRINCIPAL_ID")
    s,scope,borrowed,err:=developmentEnvironment();if err!=nil||s.Root==""||scope==""||borrowed!=""{t.Fatal("isolated normal registry required")}
    rows,err:=s.List();if err!=nil{t.Fatal("registry unavailable")};p,err:=resolve(rows,profileID);if err!=nil||p.User!=user||p.Host!=host||p.Port!=22||p.InstanceName!=instanceName{t.Fatal("target mismatch")}
    ctx,cancel:=context.WithTimeout(context.Background(),15*time.Minute);defer cancel()
    runtime:=&ssh.Runtime{Store:s,In:os.Stdin,Out:os.Stdout,Err:os.Stderr,CredentialNamespace:scope};t.Log("NORMAL_MFA_START OpenCode-main cancellation")
    stream,err:=runtime.Agenux(ctx,p);if err!=nil{t.Fatal("normal transport unavailable")}
    working:=make(chan struct{},1);client,err:=a2x.New(stream,nil,func(d a2x.Delta){if d.Phase=="working"{select{case working<-struct{}{}:default:}}});if err!=nil{stream.Close();t.Fatal("protocol unavailable")};defer client.Close()
    _,info,legacy,err:=verifyConnectedAgent(ctx,s,runtime,p,client,false,"");if err!=nil||legacy||info.InstanceID!=instanceID||info.Principal.ID!=principalID||info.Principal.Username!=user{t.Fatal("identity mismatch")};t.Log("PINNED_IDENTITY_READY")
    methods:=map[string]bool{};for _,m:=range info.Methods{methods[m]=true};if !methods["task.send"]||!methods["task.cancel"]||!methods["session.history"]{t.Fatal("capability unavailable")}
    sid,err:=client.Open(ctx,"");if err!=nil||sid==""{t.Fatal("session creation failed")};t.Log("DEDICATED_CANCEL_SESSION",sid)
    prompt:="Write the integers from 1 to 10000 in ascending order, one per line, starting with 1. Do not use tools, access the network, read or modify files, or perform any other action."
    sent:=make(chan error,1);go func(){var result json.RawMessage;sent<-client.Call(ctx,"task.send",map[string]string{"sessionId":sid,"text":prompt},&result)}();t.Log("SEND_SUBMITTED_ONCE")
    select{case <-working:case <-sent:t.Fatal("NOT_COVERED turn ended before cancellation gate; witness retained");case <-time.After(45*time.Second):t.Fatal("working state absent; witness retained")}
    // working precedes the native start; do not mislabel it provider acceptance.
    select{case <-sent:t.Fatal("NOT_COVERED turn completed before cancellation; witness retained");case <-time.After(8*time.Second):}
    bounded,stop:=context.WithTimeout(ctx,90*time.Second);defer stop()
    if err=client.Call(bounded,"task.cancel",map[string]string{"sessionId":sid},nil);err!=nil{t.Fatal("cancel not confirmed; witness retained")}
    select{case e:=<-sent:if e==nil||!strings.Contains(e.Error(),"A2X error"){t.Fatal("cancelled send did not fail remotely; witness retained")};case <-time.After(10*time.Second):t.Fatal("send survived cancel; witness retained")}
    var page struct{Messages []struct{Role,Text string}};if client.Call(bounded,"session.history",map[string]string{"sessionId":sid},&page)!=nil{t.Fatal("post-cancel history unavailable; witness retained")}
    admitted:=false;for _,m:=range page.Messages{if m.Role=="user"&&m.Text==prompt{admitted=true}};if !admitted{t.Fatal("NOT_COVERED native prompt not persisted; witness retained")}
    events,err:=client.TerminalEvents();if err!=nil{t.Fatal("terminal events unavailable")}
    if client.OpenTerminalWithOptions(bounded,a2x.TerminalOptions{Mode:"view",Cols:80,Rows:24,Term:"xterm-256color"})!=nil{t.Fatal("post-cancel native reopen failed; witness retained")}
    observed:=false;deadline:=time.NewTimer(15*time.Second);defer deadline.Stop()
    for !observed{select{case event,ok:=<-events:if !ok{t.Fatal("terminal stream closed; witness retained")};if event.SessionID==sid&&len(event.Data)>0{observed=true};case <-deadline.C:t.Fatal("post-cancel native output absent; witness retained")}}
    if client.Call(bounded,"session.stop",map[string]string{"sessionId":sid},nil)!=nil||client.Call(bounded,"session.delete",map[string]string{"sessionId":sid},nil)!=nil{t.Fatal("CLEANUP_PENDING",sid)}
    list,err:=client.Sessions(bounded);if err!=nil{t.Fatal("CLEANUP_PENDING",sid)};for _,row:=range list{if row.ID==sid{t.Fatal("CLEANUP_PENDING",sid)}}
    t.Log("PASS pending send cancelled, native prompt persisted, native view reopened; CLEANUP_CONFIRMED",sid)
}
