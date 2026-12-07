package cli

import (
    "bytes"
    "encoding/json"
    "io"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/a2x"
)

func TestDesktopBridgeConversation(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")}
    p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
    r:=&agentFake{mfa:true,advertised:[]string{"task.send"}}
    cmd:=bridgeCommand(s,r)
    cmd.SetArgs([]string{p.ID})
    cmd.SetIn(strings.NewReader("{\"id\":\"1\",\"method\":\"open\"}\n{\"id\":\"2\",\"method\":\"send\",\"session\":\"s1\",\"text\":\"hello\"}\n"))
    var out bytes.Buffer;cmd.SetOut(&out)
    if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    dec:=json.NewDecoder(&out)
    var ready,opened,reply map[string]any
    for _,v:=range []*map[string]any{&ready,&opened,&reply}{if err:=dec.Decode(v);err!=nil{t.Fatal(err)}}
    if ready["event"]!="ready"||ready["instance"]!="fixture-instance"||opened["value"]!="s1"||reply["id"]!="2"||reply["value"]!="hello"{t.Fatal(ready,opened,reply)}
    if dec.Decode(&reply)!=io.EOF{t.Fatal("unexpected event")}
}

func TestBridgeHelpAndDiscovery(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")}
    for _,args:=range [][]string{{"--help"},{"help","bridge"},{"bridge","--help"}}{
        out,err:=execute(t,s,args...);if err!=nil||!strings.Contains(out,"bridge"){t.Fatal(out,err)}
        if len(args)>1&&!strings.Contains(out,"newline-delimited JSON"){t.Fatal("missing bridge description",out)}
    }
    out,err:=execute(t,s,"bridge");if err!=nil{t.Fatal(err)}
    var discovery struct{Version int;Devices []any};if err:=json.Unmarshal([]byte(out),&discovery);err!=nil||discovery.Version!=1||len(discovery.Devices)!=0{t.Fatal(out,err)}
    if _,err:=execute(t,s,"desktop-bridge");err==nil{t.Fatal("old command still accepted")}
}

func TestBridgeRefreshesSessionTitles(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")}
    p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
    cmd:=bridgeCommand(s,&agentFake{})
    cmd.SetArgs([]string{p.ID});cmd.SetIn(strings.NewReader("{\"id\":\"refresh\",\"method\":\"sessions\"}\n"))
    var out bytes.Buffer;cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    decoder:=json.NewDecoder(&out);var ready map[string]any;if err:=decoder.Decode(&ready);err!=nil{t.Fatal(err)}
    var reply struct{ID string `json:"id"`;Value []struct{ID,Name,Title string} `json:"value"`}
    if err:=decoder.Decode(&reply);err!=nil{t.Fatal(err)}
    if reply.ID!="refresh"||len(reply.Value)!=1||reply.Value[0].Title!="Server title"{t.Fatal(reply)}
}

func TestBridgePrincipalAndLastSessionCompatibility(t *testing.T){
    for _,isolated:=range []bool{false,true}{
        s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")};p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
        if err:=s.SetSession(p.ID,"foreign-session");err!=nil{t.Fatal(err)}
        cmd:=bridgeCommand(s,&agentFake{isolated:isolated});cmd.SetArgs([]string{p.ID});cmd.SetIn(strings.NewReader(""))
        var out bytes.Buffer;cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)}
        var ready struct{Last string;WorkspaceIsolation string;Principal *struct{ID,Username string}}
        if err:=json.NewDecoder(&out).Decode(&ready);err!=nil{t.Fatal(err)}
        if ready.Last!=""{t.Fatal("foreign LastSession leaked")}
        if isolated{if ready.WorkspaceIsolation!="principal-v1"||ready.Principal==nil||ready.Principal.ID!="principal-fixture"{t.Fatal("principal not forwarded")}}else if ready.WorkspaceIsolation!=""||ready.Principal!=nil{t.Fatal("legacy server claimed isolation")}
        data,err:=os.ReadFile(filepath.Join(s.Root,"devices.json"));if err!=nil{t.Fatal(err)}
        if bytes.Contains(data,[]byte("principal"))||bytes.Contains(data,[]byte("workspaceIsolation")){t.Fatal("connection identity entered registry")}
    }
}

func TestManagedBridgeMetadataAndViewerBoundary(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")};p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
    r:=&agentFake{mfa:true,multiplex:true}
    cmd:=bridgeCommand(s,r);cmd.SetArgs([]string{p.ID});cmd.SetIn(strings.NewReader(`{"id":"open","method":"terminal.open","params":{"sessionId":"s1","mode":"view","cols":80,"rows":24}}
{"id":"input","method":"terminal.input","params":{"sessionId":"s1","attachmentId":"fixture-attachment","epoch":2,"data":"eA=="}}
{"id":"resize","method":"terminal.resize","params":{"sessionId":"s1","attachmentId":"fixture-attachment","epoch":2,"cols":120,"rows":30}}
`))
    var out bytes.Buffer;cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    dec:=json.NewDecoder(&out);var ready map[string]any;dec.Decode(&ready)
    if ready["capabilities"].(map[string]any)["terminalMultiplex"].(map[string]any)["version"]!=float64(1)||len(ready["bridgeMethods"].([]any))==0{t.Fatal(ready)}
    for _,id:=range []string{"open","input","resize"}{var reply map[string]any;if err:=dec.Decode(&reply);err!=nil{t.Fatal(err)};if reply["id"]!=id{t.Fatal(reply)};if id!="open"&&reply["error"]==nil{t.Fatal("viewer operation accepted")}}
    r.mu.Lock();defer r.mu.Unlock();for _,method:=range r.methods{if method=="terminal.input"||method=="terminal.resize"{t.Fatal("viewer operation sent remotely")}};if r.prompts!=1{t.Fatal("MFA repeated")}
}

func TestManagedBridgeImportRequiresAdvertisedMethod(t *testing.T){
    for _,allowed:=range []bool{false,true}{
        s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")};p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
        r:=&agentFake{mfa:true};if allowed{r.advertised=[]string{"session.discover","session.import"}}
        cmd:=bridgeCommand(s,r);cmd.SetArgs([]string{p.ID});cmd.SetIn(strings.NewReader(`{"id":"discover","method":"session.discover","params":{}}
{"id":"import","method":"session.import","params":{"candidateId":"candidate-one","path":"/must-not-forward"}}
`));var out bytes.Buffer;cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)}
        r.mu.Lock();seen:=false;for i,method:=range r.methods{if method=="session.import"{seen=true;if strings.Contains(string(r.params[i]),"path")||!strings.Contains(string(r.params[i]),"candidate-one"){t.Fatal("unsafe import params")}}};r.mu.Unlock()
        if seen!=allowed||r.prompts!=1{t.Fatal(seen,allowed,r.prompts)}
    }
}

func TestBridgeControlEventPreservesRunIdentity(t *testing.T){
    for _,controller:=range []string{"owner",""}{
        event:=bridgeTerminalEvent(a2x.TerminalEvent{ControlChanged:true,SessionID:"session",RunID:"run",Epoch:7,ControllerAttachmentID:controller})
        if event["event"]!="terminal.control.changed"||event["runId"]!="run"||event["epoch"]!=uint64(7)||event["sessionId"]!="session"{t.Fatal(event)}
        if controller==""{if event["controllerAttachmentId"]!=nil{t.Fatal("released controller must be null")}}else if event["controllerAttachmentId"]!=controller{t.Fatal(event)}
    }
}

func TestBridgeResizeFramePreservesGeometry(t *testing.T){
    event:=bridgeTerminalEvent(a2x.TerminalEvent{SessionID:"s",RunID:"r",Seq:4,Cols:120,Rows:40})
    if event["event"]!="terminal.data"||event["data"]!=""||event["cols"]!=120||event["rows"]!=40||event["seq"]!=uint64(4){t.Fatal(event)}
}

func TestBridgeUnsupportedOpenCodeOperationsDoNotReachServer(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")};p,_,err:=s.AddAgent("owner","example.com",7263,"stdio");if err!=nil{t.Fatal(err)}
    r:=&agentFake{advertised:[]string{"session.list","session.resume","terminal.open","delegated.call"}}
    cmd:=bridgeCommand(s,r);cmd.SetArgs([]string{p.ID});cmd.SetIn(strings.NewReader("{\"id\":\"1\",\"method\":\"send\",\"session\":\"s1\",\"text\":\"must not submit\"}\n{\"id\":\"2\",\"method\":\"history\",\"session\":\"s1\"}\n"))
    var out bytes.Buffer;cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    dec:=json.NewDecoder(&out);var ready struct{BridgeMethods []string};if err:=dec.Decode(&ready);err!=nil{t.Fatal(err)}
    for _,m:=range ready.BridgeMethods{if m=="send"||m=="history"||m=="catalog"||m=="skill.search"||m=="skill.install"{t.Fatal("unsupported advertised",m)}}
    for i:=0;i<2;i++{var reply struct{Error string};if err:=dec.Decode(&reply);err!=nil||reply.Error!="METHOD_NOT_ADVERTISED"{t.Fatal(reply,err)}}
    r.mu.Lock();defer r.mu.Unlock();for _,m:=range r.methods{if m=="task.send"||m=="session.resume"||m=="session.history"{t.Fatal("unsupported request reached server",m)}}
}

func TestBridgeAdvertisesUnifiedOpenCodeConversation(t *testing.T){
    methods:=bridgeMethods([]string{"task.send","session.history","composer.catalog"});seen:=map[string]bool{};for _,method:=range methods{seen[method]=true}
    if !seen["send"]||!seen["history"]||!seen["catalog"]||seen["skill.install"]||seen["skill.search"]{t.Fatal("common capabilities incorrectly filtered")}
}
