package a2x

import (
    "context"
    "encoding/json"
    "net"
    "testing"
    "time"
)

func TestViewportChangedIsScopedAndCoalesced(t *testing.T){
    c:=&Client{session:"s",attachment:TerminalAttachment{RunID:"r",AttachmentID:"a",ViewportVersion:1}}
    changes:=c.ViewportChanges()
    for _,id:=range []string{"sessionId","runId","attachmentId"}{
        h:=map[string]any{"sessionId":"s","runId":"r","attachmentId":"a","seq":999}
        h[id]="foreign";raw,_:=json.Marshal(h);c.receiveViewportChange(raw)
    }
    if c.ViewportSequence()!=0||len(changes)>0{t.Fatal("foreign frame")}
    for _,seq:=range []int{1,50,2,50}{
        raw,_:=json.Marshal(map[string]any{"sessionId":"s","runId":"r","attachmentId":"a","seq":seq})
        c.receiveViewportChange(raw)
    }
    if len(changes)!=1||c.ViewportSequence()!=50{t.Fatal("lost notification or duplicate")}
}
func TestViewportRejectsForeignRunAndOversizeOpen(t *testing.T){
    local,remote:=net.Pipe();c,_:=New(local,nil,nil);defer c.Close();defer remote.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
    c.session="s";c.capabilities=Capabilities{Terminal:true,TerminalMultiplex:&TerminalMultiplex{Version:1}}
    done:=make(chan struct{})
    go func(){
        defer close(done)
        enc,dec:=json.NewEncoder(remote),json.NewDecoder(remote)
        for i:=0;i<4;i++{
            var m message;if dec.Decode(&m)!=nil{return}
            var params map[string]any;json.Unmarshal(m.Params,&params)
            result:=map[string]any{"runId":"foreign"}
            if i<2{
                _,present:=params["viewportVersion"]
                if present!=(i==1){t.Error("wrong negotiation")}
                result=map[string]any{"runId":"r","attachmentId":"a","role":"view","epoch":1}
                if i==1{result["viewportVersion"]=1}
            }else if params["runId"]!="r"||params["sessionId"]!="s"||params["attachmentId"]!="a"{t.Error("unscoped request")}
            if i==2&&params["afterSeq"]!=float64(0){t.Error("explicit zero lost")}
            enc.Encode(map[string]any{"jsonrpc":"2.0","id":m.ID,"result":result})
        }
    }()
    for _,cols:=range []int{401,400}{
        if err:=c.OpenTerminalWithOptions(ctx,TerminalOptions{Cols:cols,Rows:160,ViewportVersion:1});err!=nil{t.Fatal(err)}
    }
    seq:=uint64(0)
    if _,err:=c.Snapshot(ctx,&seq);err==nil{t.Fatal("accepted foreign snapshot")}
    if _,err:=c.Scrollback(ctx,5);err==nil{t.Fatal("accepted foreign history")}
    <-done
}
