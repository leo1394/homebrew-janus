package cli

import (
    "bufio"
    "context"
    "encoding/json"
    "encoding/base64"
    "github.com/leo1394/homebrew-janus/internal/mcpshare"
    "errors"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
)

// One process owns one authenticated device. Requests run serially and deltas
// are emitted while task.send is awaiting the authoritative final response.
func bridgeCommand(s store.Store,r janus.SSHRuntime)*cobra.Command{
    var share string
    command:=&cobra.Command{Use:"bridge [ID|NAME]",Short:"Bridge desktop clients to authenticated A2X agent sessions.",Long:"Exchange newline-delimited JSON over stdin/stdout for desktop client integration. Without a target, list saved A2X agent devices as JSON. With an ID or name, connect to a verified A2X agent using the existing SSH and native authentication flow.\n\nSupports sessions, projects, history, model and skill discovery, skill installation, and streaming messages, subject to server capabilities. One device is connected per bridge process.",Example:"  janus bridge\n  janus bridge my-agent",Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        rows,err:=s.List();if err!=nil{return err}
        enc:=json.NewEncoder(cmd.OutOrStdout())
        if len(args)==0{
            devices:=[]map[string]string{}
            for _,p:=range rows{if p.IsAgent(){devices=append(devices,map[string]string{"id":p.ID,"name":p.Name,"type":p.DeviceType()})}}
            return enc.Encode(map[string]any{"version":1,"managedSessionsVersion":1,"devices":devices})
        }
        p,err:=resolve(rows,args[0]);if err!=nil{return err}
        transport,ok:=r.(agentTransport);if !ok||!p.IsAgent(){return errors.New("A2X device required")}
        stream,err:=transport.Agenux(cmd.Context(),p);if err!=nil{return err};defer stream.Close()
        var mu sync.Mutex
        emit:=func(value any)error{mu.Lock();defer mu.Unlock();return enc.Encode(value)}
        tools,closeTools,err:=mcpshare.Load(cmd.Context(),share,cmd.ErrOrStderr());if err!=nil{return err};defer closeTools()
        gate:=newSharedTurn(tools,emit)
        client,err:=a2x.New(stream,tools,func(d a2x.Delta){emit(map[string]any{"event":"delta","session":d.SessionID,"text":d.Text,"phase":d.Phase})});if err!=nil{return err};defer client.Close()
        p,info,legacy,err:=verifyConnectedAgent(cmd.Context(),s,r,p,client,false,"");if err!=nil{return err}
        if legacy{return errors.New("the device did not provide a verifiable Agent identity")}
        if share!=""{
            if len(tools)==0||!info.Capabilities.ClientTools{return errors.New("remote clientTools or local allowlist unavailable")}
            return serveSharedBridge(cmd.Context(),cmd.InOrStdin(),client,gate,emit,info.Methods)
        }
        history:=false
        for _,method:=range info.Methods{if method=="session.history"{history=true}}
        ctx,stop:=context.WithTimeout(cmd.Context(),30*time.Second)
        sessions,err:=client.Sessions(ctx);stop();if err!=nil{return err}
        if err=emit(map[string]any{"event":"ready","sessions":sessions,"last":currentLastSession(sessions,p.LastSession),"methods":info.Methods,"history":history,"instance":info.InstanceID,"principal":info.Principal,"workspaceIsolation":info.Capabilities.WorkspaceIsolation,"capabilities":client.Capabilities(),"bridgeMethods":bridgeMethods(info.Methods)});err!=nil{return err}
        var terminalOnce sync.Once
        var terminalForwardDone chan struct{}
        defer func(){client.Close();if terminalForwardDone!=nil{<-terminalForwardDone}}()
        forwardTerminal:=func()error{
            events,err:=client.TerminalEvents();if err!=nil{return err}
            terminalOnce.Do(func(){terminalForwardDone=make(chan struct{});go func(){defer close(terminalForwardDone);for{select{
            case <-client.Done():return
            case e:=<-events:
                event:=bridgeTerminalEvent(e)
                if emit(event)!=nil{client.Close();return}
            }}}()});return nil
        }
        scanner:=bufio.NewScanner(cmd.InOrStdin());scanner.Buffer(make([]byte,4096),1<<20)
        lines:=make(chan []byte)
        finished:=make(chan struct{});defer close(finished)
        go func(){defer close(lines);for scanner.Scan(){line:=append([]byte(nil),scanner.Bytes()...);select{case lines<-line:case <-finished:return}}}()
        for {
            var line []byte
            select{case <-client.Done():return errors.New("remote device disconnected");case data,ok:=<-lines:if !ok{return scanner.Err()};line=data}
            var q struct{ID,Method,Session,Text,Name,Project,Query,Source string;Before *int; Model json.RawMessage; Images json.RawMessage; Params json.RawMessage; Archived *bool; Exclusive bool}
            if err=json.Unmarshal(line,&q);err!=nil{return err}
            ctx,stop:=context.WithTimeout(cmd.Context(),10*time.Minute)
            var value any
            if !bridgeMethodAvailable(q.Method,info.Methods){err=errors.New("METHOD_NOT_ADVERTISED")}else{switch q.Method{
            case "sessions":
                if q.Archived==nil{value,err=client.Sessions(ctx)}else{var result struct{Sessions []a2x.Session `json:"sessions"`};err=client.Call(ctx,"session.list",map[string]bool{"archived":*q.Archived},&result);value=result.Sessions}
            case "open":
                var id string
                if q.Exclusive{if q.Project!=""||q.Session!=""{err=errors.New("exclusive open requires a new session");break};id,err=client.OpenExclusive(ctx)}else if q.Project!=""{
                    var opened struct{SessionID string `json:"sessionId"`}
                    err=client.Call(ctx,"session.open",map[string]string{"project":q.Project},&opened);id=opened.SessionID
                }else{id,err=client.Open(ctx,q.Session)}
                value=id
                if err==nil{err=s.SetSession(p.ID,id)}
            case "project.list","project.create","project.archive","project.delete","session.archive","session.rename","session.delete":
                var result json.RawMessage
                params:=map[string]any{"sessionId":q.Session,"name":q.Name};if q.Archived!=nil{params["archived"]=*q.Archived};err=client.Call(ctx,q.Method,params,&result);value=result
            case "skill.search","skill.install":
                params:=map[string]string{"query":q.Query}
                if q.Method=="skill.install"{params=map[string]string{"name":q.Name,"source":q.Source}}
                var result json.RawMessage
                err=client.Call(ctx,q.Method,params,&result);value=result
            case "terminal.open":
                var options a2x.TerminalOptions
                if json.Unmarshal(q.Params,&options)!=nil||options.SessionID==""{err=errors.New("terminal.open requires params.sessionId and terminal dimensions");break}
                if client.ActiveSession()!=options.SessionID{
                    if options.Mode=="view"{_,err=client.ResumeForViewing(ctx,options.SessionID)}else{
                        _,err=client.Open(ctx,options.SessionID)
                        if err!=nil&&err.Error()=="SESSION_OBSERVE_ONLY"{options.Mode="view";_,err=client.ResumeForViewing(ctx,options.SessionID)}
                    }
                    if err!=nil{break}
                }
                if err=forwardTerminal();err!=nil{break}
                err=client.OpenTerminalWithOptions(ctx,options);value=client.Attachment()
            case "terminal.input","terminal.resize","terminal.control.acquire","terminal.control.release","terminal.detach","terminal.read","session.stop":
                if !client.Multiplex(){err=errors.New("terminal multiplex is unavailable");break}
                var params map[string]any
                if json.Unmarshal(q.Params,&params)!=nil||params==nil{err=errors.New("terminal request requires params");break}
                if q.Method=="terminal.control.acquire"&&params["takeover"]==true{if err=client.ValidateTerminalTakeover();err!=nil{break}}
                if q.Method=="terminal.input"||q.Method=="terminal.resize"{
                    a:=client.Attachment()
                    if a.Role!="control"||params["attachmentId"]!=a.AttachmentID||params["sessionId"]!=client.ActiveSession()||params["epoch"]!=float64(a.Epoch){err=errors.New("READ_ONLY_ATTACHMENT or STALE_CONTROL");break}
                }
                var result json.RawMessage
                err=client.Call(ctx,q.Method,params,&result);value=result
            case "session.discover","session.import","session.external.list","session.external.attach":
                supported:=false;for _,method:=range info.Methods{if method==q.Method{supported=true}}
                if !supported{err=errors.New("server does not advertise this session operation");break}
                params:=map[string]string{}
                var supplied struct{CandidateID string `json:"candidateId"`;TargetID string `json:"targetId"`}
                if len(q.Params)>0&&json.Unmarshal(q.Params,&supplied)!=nil{err=errors.New("invalid session operation params");break}
                if q.Method=="session.import"{if supplied.CandidateID==""{err=errors.New("candidateId required");break};params["candidateId"]=supplied.CandidateID}
                if q.Method=="session.external.attach"{if supplied.TargetID==""{err=errors.New("targetId required");break};params["targetId"]=supplied.TargetID}
                var result json.RawMessage;err=client.Call(ctx,q.Method,params,&result);value=result
            case "catalog":
                var catalog json.RawMessage
                err=client.Call(ctx,"composer.catalog",struct{}{},&catalog);value=catalog
            case "history":
                var page json.RawMessage
                err=client.Call(ctx,"session.history",map[string]any{"sessionId":q.Session,"before":q.Before},&page);value=page
            case "send":
                _,err=client.Open(ctx,q.Session)
                if err==nil{
                    params:=map[string]any{"sessionId":q.Session,"text":q.Text}
                    if len(q.Model)>0{params["model"]=q.Model}
                    if len(q.Images)>0{params["images"]=q.Images}
                    encoded,encodeErr:=json.Marshal(params)
                    if encodeErr!=nil||len(encoded)>1000000{err=errors.New("message exceeds A2X frame limit");break}
                    var answer struct{Text string `json:"text"`}
                    err=client.Call(ctx,"task.send",params,&answer);value=answer.Text
                }
            default:err=errors.New("unknown desktop request")
            }
            }
            stop()
            reply:=map[string]any{"id":q.ID,"value":value}
            if err!=nil{reply["error"]=err.Error()}
            if err=emit(reply);err!=nil{return err}
        }
    }}
    command.Flags().StringVar(&share,"share-mcp","","Share exact local MCP tools in a new desktop session")
    return command
}

func bridgeMethods(advertised ...[]string)[]string{all:=[]string{"sessions","open","project.list","project.create","project.archive","project.delete","session.archive","session.rename","session.delete","skill.search","skill.install","catalog","history","send","terminal.open","terminal.input","terminal.resize","terminal.control.acquire","terminal.control.release","terminal.detach","terminal.read","session.stop","session.discover","session.import","session.external.list","session.external.attach"};if len(advertised)==0{return all};result:=[]string{};for _,method:=range all{if bridgeMethodAvailable(method,advertised[0]){result=append(result,method)}};return result}

func bridgeTerminalEvent(e a2x.TerminalEvent)map[string]any{
    event:=map[string]any{"sessionId":e.SessionID,"runId":e.RunID}
    if e.Cols>0&&e.Rows>0{event["cols"]=e.Cols;event["rows"]=e.Rows}
    if e.Ready{event["event"]="terminal.ready"}else if e.ControlChanged{event["event"]="terminal.control.changed";event["epoch"]=e.Epoch;event["controllerAttachmentId"]=e.ControllerAttachmentID;if e.ControllerAttachmentID==""{event["controllerAttachmentId"]=nil}}else if e.Exit{event["event"]="terminal.exit";event["code"]=e.Code;event["lastSeq"]=e.LastSeq}else{event["event"]="terminal.data";event["data"]=base64.StdEncoding.EncodeToString(e.Data);event["seq"]=e.Seq}
    return event
}

func bridgeMethodAvailable(method string,advertised []string)bool{
    required:="";switch method{case "send":required="task.send";case "history":required="session.history";case "catalog":required="composer.catalog";case "skill.search","skill.install":required=method}
    if required==""{return true};for _,name:=range advertised{if name==required{return true}};return false
}
