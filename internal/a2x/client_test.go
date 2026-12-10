package a2x

import (
    "context"
    "encoding/json"
    "net"
    "testing"
    "time"
)
func TestConversationAndToolBoundary(t *testing.T) {
    local,remote:=net.Pipe()
    calls:=0
    c,err:=New(local,[]SharedTool{{Tool:Tool{Name:"approved",InputSchema:json.RawMessage(`{"type":"object"}`)},Call:func(ctx context.Context,call ToolCall)(ToolResult,error){calls++;return ToolResult{Content:[]Content{{Type:"text",Text:"local result"}}},nil}}},nil)
    if err!=nil{t.Fatal(err)};defer c.Close()
    done:=make(chan error,1)
    go func(){
        defer remote.Close();dec:=json.NewDecoder(remote);enc:=json.NewEncoder(remote)
        reply:=func(m message,result string)error{return enc.Encode(message{Version:"2.0",ID:m.ID,Result:json.RawMessage(result)})}
        var m message
        if err:=dec.Decode(&m);err!=nil{done<-err;return}
        if m.Method!="initialize"{t.Error(m.Method)}
        var init struct{Version int;Tools []Tool};json.Unmarshal(m.Params,&init)
        if init.Version!=1||len(init.Tools)!=1||init.Tools[0].Name!="approved"{t.Error("unexpected shared capabilities")}
        if err:=reply(m,`{}`);err!=nil{done<-err;return}
        if err:=dec.Decode(&m);err!=nil{done<-err;return}
        if m.Method!="session.open"{t.Error(m.Method)}
        if err:=reply(m,`{"sessionId":"s1"}`);err!=nil{done<-err;return}
        if err:=dec.Decode(&m);err!=nil{done<-err;return}
        if m.Method!="task.send"{t.Error(m.Method)}
        for _,test:=range []struct{name,session string;allowed bool}{{"hidden","s1",false},{"approved","other",false},{"approved","s1",true}}{
            params,_:=json.Marshal(ToolCall{SessionID:test.session,Name:test.name,Arguments:json.RawMessage(`{}`)})
            if err:=enc.Encode(message{Version:"2.0",ID:json.RawMessage(`"server-request"`),Method:"clientTool.call",Params:params});err!=nil{done<-err;return}
            var response message;if err:=dec.Decode(&response);err!=nil{done<-err;return}
            if (response.Error==nil)!=test.allowed {t.Error("tool authorization boundary",test,response)}
        }
        done<-reply(m,`{"text":"finished"}`)
    }()
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
    if err:=c.Initialize(ctx);err!=nil{t.Fatal(err)}
    if _,err:=c.Open(ctx,"");err!=nil{t.Fatal(err)}
    result,err:=c.Send(ctx,"hello");if err!=nil||result!="finished"{t.Fatal(result,err)}
    if err:=<-done;err!=nil{t.Fatal(err)}
    if calls!=1{t.Fatal("unshared or wrong-session tool executed",calls)}
}
func TestDisconnectUnblocksRequest(t *testing.T){
    local,remote:=net.Pipe();c,err:=New(local,nil,nil);if err!=nil{t.Fatal(err)};defer c.Close()
    go func(){var m message;json.NewDecoder(remote).Decode(&m);remote.Close()}()
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
    if err:=c.Initialize(ctx);err==nil{t.Fatal("disconnect accepted")}
}

func TestExclusiveSessionRequiresCapabilityAndExplicitRequest(t *testing.T){
    local,remote:=net.Pipe();c,err:=New(local,nil,nil);if err!=nil{t.Fatal(err)}
    defer c.Close();defer remote.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
    if _,err=c.OpenExclusive(ctx);err==nil{t.Fatal("unadvertised exclusive mode accepted")}
    c.capabilities.TerminalMultiplex=&TerminalMultiplex{Version:1,ExclusiveSession:true}
    go func(){
        var m message;if json.NewDecoder(remote).Decode(&m)!=nil{return}
        var p struct{Exclusive bool};json.Unmarshal(m.Params,&p)
        if m.Method!="session.open"||!p.Exclusive{t.Error("missing exclusive request")}
        json.NewEncoder(remote).Encode(message{Version:"2.0",ID:m.ID,Result:json.RawMessage(`{"sessionId":"exclusive"}`)})
    }()
    if id,err:=c.OpenExclusive(ctx);err!=nil||id!="exclusive"{t.Fatal(id,err)}
    c.attachment=TerminalAttachment{Role:"view",ObserveOnly:true}
    for _,takeover:=range []bool{false,true}{if err:=c.AcquireTerminal(ctx,takeover);err==nil||err.Error()!="SESSION_OBSERVE_ONLY"{t.Fatal(err)}}
}

func TestExclusiveRecoveryAcrossConnections(t *testing.T){
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    saved:=""
    for _,step:=range []string{"open","denied","recover"}{
        local,remote:=net.Pipe();c,err:=New(local,nil,nil);if err!=nil{t.Fatal(err)}
        c.capabilities.TerminalMultiplex=&TerminalMultiplex{Version:1,ExclusiveSession:true,ExclusiveRecoveryVersion:1}
        c.RecoveryStore=func(_ context.Context,id,token string)(string,error){
            if id!="sid"{t.Fatal("wrong session scope")};if token!=""{saved=token};return saved,nil
        }
        go func(step string){
            var m message;if json.NewDecoder(remote).Decode(&m)!=nil{return}
            var p struct{Exclusive bool;SessionID,RecoveryToken string};json.Unmarshal(m.Params,&p)
            reply:=message{Version:"2.0",ID:m.ID}
            if step=="open"{
                if m.Method!="session.open"||!p.Exclusive{t.Error("exclusive open missing")}
                reply.Result=json.RawMessage(`{"sessionId":"sid","recoveryToken":"first"}`)
            }else{
                if m.Method!="session.recover"||p.SessionID!="sid"||p.RecoveryToken!="first"{t.Error("invalid recovery request")}
                if step=="denied"{reply.Error=&rpcError{-32001,"SESSION_OBSERVE_ONLY"}}else{reply.Result=json.RawMessage(`{"sessionId":"sid","recoveryToken":"second"}`)}
            }
            json.NewEncoder(remote).Encode(reply)
        }(step)
        if step=="open"{_,err=c.OpenExclusive(ctx)}else{_,err=c.Open(ctx,"sid")}
        if step=="denied"{if err==nil||err.Error()!="SESSION_OBSERVE_ONLY"||saved!="first"||c.ActiveSession()!=""{t.Fatal("denial changed owner state")}}else if err!=nil||c.ActiveSession()!="sid"{t.Fatal("selection failed",err)}
        remote.Close();c.Close()
    }
    if saved!="second"{t.Fatal("credential did not rotate")}
}
