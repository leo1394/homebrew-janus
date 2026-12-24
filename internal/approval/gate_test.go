package approval

import (
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "io"
    "net"
    "net/http/httptest"
    "strconv"
    "strings"
    "testing"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

func TestGate(t *testing.T){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    gate,err:=New(pub,[]byte("certificate"))
    if err!=nil{t.Fatal(err)}
    proofFor:=func(action,ref string,ts int64)proof{
        h:=sha256.Sum256([]byte("janus-approval-v1|"+gate.pin+"|"+action+"|"+ref+"|"+strconv.FormatInt(ts,10)))
        sig,_:=ecdsa.SignASN1(rand.Reader,key,h[:])
        return proof{Action:action,Ref:ref,Signature:base64.StdEncoding.EncodeToString(sig),Time:ts}
    }
    call:=func(q proof)*httptest.ResponseRecorder{
        b,_:=json.Marshal(q)
        w:=httptest.NewRecorder()
        gate.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(b)))
        return w
    }
    for _,action:=range []string{"approve","deny","disconnect","expired"}{
        ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
        gate.mu.Lock();gate.next=time.Time{};gate.mu.Unlock()
        done:=make(chan error,1)
        go func(){done<-gate.Wait(ctx,cancel,Target{Host:"fixture",Database:"sample"})}()
        var env struct{State string;Ticket []byte}
        var watchID string
        for env.State==""{
            if ctx.Err()!=nil{t.Fatal("missing request")}
            q:=proofFor("list",digest([]byte(time.Now().String())),time.Now().Unix())
            w:=call(q)
            if w.Code==204{time.Sleep(time.Millisecond);continue}
            if w.Code!=200||json.Unmarshal(w.Body.Bytes(),&env)!=nil||call(q).Code!=409{t.Fatal("list")}
            watchID=w.Header().Get("X-Janus-Watch")
            if len(watchID)!=64||watchID==digest(env.Ticket){t.Fatal("invalid watch capability")}
        }
        ref:=digest(env.Ticket)
        ts:=time.Now().Unix()
        yes:=proofFor("approve",ref,ts)
        bad:=yes;bad.Action="deny"
        if call(bad).Code!=403||call(proofFor("approve",strings.Repeat("0",64),ts)).Code!=409||call(proofFor("approve",ref,ts-90)).Code!=400{t.Fatal("tamper")}
        switch action{
        case "approve":
            codes:=make(chan int,2)
            for range 2{go func(){codes<-call(yes).Code}()}
            a,b:=<-codes,<-codes
            if a+b!=204+409||<-done!=nil{t.Fatal("double consumption",a,b)}
            if call(proofFor("revoke",ref,ts)).Code!=204||ctx.Err()==nil{t.Fatal("revoke")}
        case "deny":
            if call(proofFor("deny",ref,ts)).Code!=204||<-done==nil{t.Fatal("deny")}
        default:
            if action=="expired"{
                gate.mu.Lock();gate.current.deadline=time.Now().Add(-time.Second);gate.mu.Unlock()
                if call(yes).Code!=409{t.Fatal("expiry")}
            }
            cancel()
            if <-done==nil{t.Fatal("disconnect")}
        }
        if call(yes).Code!=409{t.Fatal("late proof")}
        if watchStatus(gate,watchID)!=204{t.Fatal("watch survived",action)}
        cancel()
    }
}

func watchStatus(g *Gate,id string)int{
    r:=httptest.NewRequest("POST","/v1/approval/watch",nil)
    r.Header.Set("X-Janus-Watch",id)
    w:=httptest.NewRecorder()
    g.ServeHTTP(w,r)
    if w.Body.Len()!=0||w.Header().Get("Cache-Control")!="no-store"{return -1}
    return w.Code
}

func TestWatchPendingAndDisconnect(t *testing.T){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    g,err:=New(pub,[]byte("certificate"))
    if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithTimeout(context.Background(),9*time.Second)
    defer cancel()
    ready:=make(chan struct{})
    done:=make(chan error,1)
    go func(){done<-g.WaitReady(ctx,cancel,Target{Host:"fixture"},ready)}()
    select{case <-ready:case <-ctx.Done():t.Fatal("missing ticket")}
    g.mu.Lock()
    id:=g.current.watchID()
    g.mu.Unlock()
    if watchStatus(g,"")!=400||watchStatus(g,digest([]byte("other")))!=204{t.Fatal("watch scope")}
    if watchStatus(g,id)!=202{t.Fatal("pending request disappeared")}
    result:=make(chan int,1)
    go func(){result<-watchStatus(g,id)}()
    select{case <-result:t.Fatal("watch ended while pending");case <-time.After(50*time.Millisecond):}
    cancel()
    select{
    case status:=<-result:if status!=204{t.Fatal("disconnected",status)}
    case <-time.After(time.Second):t.Fatal("watch did not wake up on disconnect")
    }
    if <-done==nil{t.Fatal("watch cannot authorize")}
}

func TestForwardLeaseApprovalAndRevocation(t *testing.T){
    t.Run("mysql",func(t *testing.T){testForwardLease(t,api.ReadScope)})
    t.Run("ssh",func(t *testing.T){testForwardLease(t,api.SSHScope)})
}

func testForwardLease(t *testing.T,scope string){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    g,err:=New(pub,[]byte("certificate"))
    if err!=nil{t.Fatal(err)}
    send:=func(action,ref string)proof{
        ts:=time.Now().Unix()
        hash:=sha256.Sum256([]byte("janus-approval-v1|"+g.pin+"|"+action+"|"+ref+"|"+strconv.FormatInt(ts,10)))
        sig,_:=ecdsa.SignASN1(rand.Reader,key,hash[:])
        q:=proof{Action:action,Ref:ref,Time:ts,Signature:base64.StdEncoding.EncodeToString(sig)}
        body,_:=json.Marshal(q)
        w:=httptest.NewRecorder()
        g.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(body)))
        if w.Code!=204{t.Fatal(action,w.Code)}
        return q
    }
    c,plugin:=net.Pipe()
    defer c.Close()
    c.SetDeadline(time.Now().Add(3*time.Second))
    if scope==api.SSHScope{go g.ForwardSSH(plugin,"fixture")}else{go g.ForwardLease(plugin,"fixture")}
    raw,_:=json.Marshal(Ticket{Target:Target{Host:"fixture",Database:"sample"},HostPin:g.pin,KeyID:g.keyID,
        Challenge:digest([]byte("test")),Expires:time.Now().Unix()+60,Scope:scope})
    if _,err=c.Write(append(raw,'\n'));err!=nil{t.Fatal(err)}
    deadline:=time.Now().Add(time.Second)
    for{
        g.mu.Lock();pending:=g.current!=nil;g.mu.Unlock()
        if pending{break}
        if time.Now().After(deadline){t.Fatal("no pending ticket")}
        time.Sleep(time.Millisecond)
    }
    expected:=send("approve",digest(raw))
    var q proof
    if err=json.NewDecoder(c).Decode(&q);err!=nil||q!=expected{t.Fatal("proof not forwarded",err)}
    g.mu.Lock();active:=g.current!=nil&&g.current.state=="authorized";g.mu.Unlock()
    if !active{t.Fatal("lease disappeared before revoke")}
    send("revoke",digest(raw))
    if _,err=c.Read(make([]byte,1));err!=io.EOF{t.Fatal("revoke did not close Core socket",err)}
}
