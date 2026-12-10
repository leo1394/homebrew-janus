package cli

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

type sharedTurn struct {
    sync.Mutex
    session, request string
    next uint64
    context context.Context
    revoke context.CancelFunc
}
func newSharedTurn(tools []a2x.SharedTool,emit func(any)error)*sharedTurn{
    gate:=&sharedTurn{}
    for i:=range tools{
        original:=tools[i].Call
        tools[i].Call=func(ctx context.Context,call a2x.ToolCall)(a2x.ToolResult,error){
            gate.Lock()
            session,request,active:=gate.session,gate.request,gate.context
            id:=call.RequestID;if id==""{gate.next++;id=fmt.Sprintf("local-%d",gate.next)}
            gate.Unlock()
            if active==nil||active.Err()!=nil||session==""||session!=call.SessionID||request==""{return a2x.ToolResult{},errors.New("no authorized desktop turn")}
            e:=map[string]any{"event":"tool.started","session":session,"requestId":request,"name":call.Name,"toolId":id}
            if err:=emit(e);err!=nil{return a2x.ToolResult{},err}
            callCtx,cancel:=context.WithCancel(active);stop:=context.AfterFunc(ctx,cancel)
            defer cancel();defer stop()
            if err:=callCtx.Err();err!=nil{return a2x.ToolResult{},err}
            result,err:=original(callCtx,call)
            e["event"]="tool.completed"
            if err!=nil{e["error"]="local tool failed"}else{e["result"]=result}
            if outputErr:=emit(e);outputErr!=nil{return a2x.ToolResult{},outputErr};return result,err
        }
    }
    return gate
}

func (g *sharedTurn) stop(){
    g.Lock();defer g.Unlock();if g.revoke!=nil{g.revoke()};g.context=nil;g.request=""
}

func serveSharedBridge(ctx context.Context,input io.Reader,c *a2x.Client,gate *sharedTurn,emit func(any)error,methods []string)error{
    defer gate.stop()
    advertised:=map[string]bool{};for _,m:=range methods{advertised[m]=true}
    if !advertised["task.send"]||!advertised["task.cancel"]{return errors.New("remote send/cancel unavailable")}
    if err:=emit(map[string]any{"event":"ready","sharedTools":true});err!=nil{return err}
    type command struct{ID,Method,Session,Text string}
    lines:=make(chan command);done:=make(chan struct{});defer close(done)
    go func(){defer close(lines);s:=bufio.NewScanner(input);s.Buffer(make([]byte,4096),1<<20);for s.Scan(){var q command;if json.Unmarshal(s.Bytes(),&q)!=nil{return};select{case lines<-q:case <-done:return}}}()
    var session string
    type reply struct{id,text string;err error}
    answers:=make(chan reply,1)
    for{select{
    case <-ctx.Done():return ctx.Err()
    case <-c.Done():return errors.New("agent disconnected")
    case a:=<-answers:
        gate.stop()
        r:=map[string]any{"id":a.id,"value":a.text};if a.err!=nil{r["error"]=a2x.PublicDiagnostic(a.err)}
        if err:=emit(r);err!=nil{return err}
    case q,ok:=<-lines:
        if !ok{return nil}
        r:=map[string]any{"id":q.ID}
        gate.Lock();busy:=gate.request!="";gate.Unlock()
        switch{
        case q.Method=="open"&&session==""&&q.Session=="":
            timeout,stop:=context.WithTimeout(ctx,30*time.Second);sid,err:=c.Open(timeout,"");stop()
            if err!=nil{return err};session=sid;r["value"]=sid
        case q.Method=="send"&&!busy&&q.Session==session&&session!=""&&q.Text!=""&&q.ID!="":
            gate.Lock();gate.session=session;gate.request=q.ID;gate.context,gate.revoke=context.WithCancel(ctx);gate.Unlock()
            go func(){timeout,stop:=context.WithTimeout(ctx,10*time.Minute);defer stop();answer,err:=c.Send(timeout,q.Text);answers<-reply{q.ID,answer,err}}();continue
        case q.Method=="cancel"&&busy&&q.Session==session:
            gate.stop()
            timeout,stop:=context.WithTimeout(ctx,12*time.Second);err:=c.Call(timeout,"task.cancel",map[string]string{"sessionId":session},nil);stop()
            if err!=nil{return err};r["value"]=true
            return emit(r)
        default:r["error"]="invalid shared-session operation"
        }
        if err:=emit(r);err!=nil{return err}
    }}
}
