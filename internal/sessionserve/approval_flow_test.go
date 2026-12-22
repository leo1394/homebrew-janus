package sessionserve

import (
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net"
    "net/http/httptest"
    "os"
    "sync/atomic"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestRemoteApprovalFlow(t *testing.T){
    dir,err:=os.MkdirTemp("","ja-")
    if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(dir)
    s:=store.Store{Root:dir}
    p,a,_,err:=s.PrepareDatabase("mysql","reader","localhost",3306,"sample","","verify")
    if err!=nil{t.Fatal(err)}
    p,err=s.RegisterDatabase(p,a)
    if err!=nil{t.Fatal(err)}
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    cert:=[]byte("fixture")
    gate,_:=approval.New(pub,cert)
    c,server:=net.Pipe()
    defer c.Close()
    c.SetDeadline(time.Now().Add(5*time.Second))
    var opened atomic.Int32
    b:=&fakeBackend{}
    done:=make(chan error,1)
    go func(){
        done<-serveApproved(context.Background(),s,server,gate,p,"fixture","uid=1000","v1",func(_ context.Context,target janus.Profile)(backend,error){
            if target!=p{t.Error("target mismatch")}
            opened.Add(1)
            return b,nil
        })
    }()
    send:=func(method string,params any){
        if err:=json.NewEncoder(c).Encode(map[string]any{"version":1,"requestID":"test","method":method,"parameters":params});err!=nil{t.Fatal(err)}
    }
    read:=func()map[string]any{
        var r struct{Response map[string]any}
        if err:=json.NewDecoder(c).Decode(&r);err!=nil{t.Fatal(err)}
        return r.Response
    }
    send("session.request",leaseRequest{Resource:p.ID,Scope:scope{Database:"sample",Access:"read"}})
    call:=func(action string,data []byte)*httptest.ResponseRecorder{
        ref:=fmt.Sprintf("%x",sha256.Sum256(data))
        ts:=time.Now().Unix()
        msg:=fmt.Sprintf("janus-approval-v1|%x|%s|%s|%d",sha256.Sum256(cert),action,ref,ts)
        sum:=sha256.Sum256([]byte(msg))
        sig,_:=ecdsa.SignASN1(rand.Reader,key,sum[:])
        body,_:=json.Marshal(map[string]any{"Action":action,"Ref":ref,"Time":ts,"Signature":base64.StdEncoding.EncodeToString(sig)})
        w:=httptest.NewRecorder()
        gate.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(body)))
        return w
    }
    var env struct{Ticket []byte}
    for i:=0;i<100;i++{
        w:=call("list",[]byte{byte(i)})
        if w.Code==200{if err:=json.Unmarshal(w.Body.Bytes(),&env);err!=nil{t.Fatal(err)};break}
        time.Sleep(time.Millisecond)
    }
    if len(env.Ticket)==0||opened.Load()!=0{t.Fatal("pending")}
    if call("approve",env.Ticket).Code!=204{t.Fatal("approval")}
    r:=read()
    id,_:=r["sessionID"].(string)
    if id==""||opened.Load()!=1||r["scope"].(map[string]any)["readAccess"]!="current-database"{t.Fatal(r)}
    send("session.execute",execution{Session:id,Operation:"sql.inspect"})
    if read()["result"]==nil||b.calls.Load()!=1{t.Fatal("inspect")}
    send("session.execute",execution{Session:id,Operation:"sql.delete"})
    if read()["error"]!="scope_denied"||b.calls.Load()!=1{t.Fatal("write")}
    if call("revoke",env.Ticket).Code!=204{t.Fatal("revoke")}
    select{
    case <-done:if !b.closed.Load(){t.Fatal("backend left open")}
    case <-time.After(time.Second):t.Fatal("lease survived revocation")
    }
}
