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
    "net/http/httptest"
    "strconv"
    "testing"
    "time"
)

func TestConnectionProof(t *testing.T){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    for _,action:=range []string{"approve","deny","cancel"}{
        t.Run(action,func(t *testing.T){
            g,err:=New(pub,[]byte("fixture"))
            if err!=nil{t.Fatal(err)}
            ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
            defer cancel()
            now:=time.Now().Unix()
            ticket:=Ticket{Target:Target{Host:"mac",Actor:"Janus · macOS",Device:"fixture",Address:"sample.invalid",Database:"此账号可访问的全部库表",Revision:"MySQL · TLS 已关闭"},HostPin:g.pin,KeyID:g.keyID,Challenge:digest([]byte(action)),Expires:now+30,Scope:"允许本机 Agent 只读访问，写入需另行授权"}
            raw,_:=json.Marshal(ticket)
            if _,err:=g.ConnectionProof(ctx,"other",raw);err==nil{t.Fatal("wrong host")}
            ticket.Expires=now-1
            stale,_:=json.Marshal(ticket)
            if _,err:=g.ConnectionProof(ctx,"mac",stale);err==nil{t.Fatal("expired")}
            done:=make(chan proof,1)
            go func(){q,_:=g.ConnectionProof(ctx,"mac",raw);done<-q}()
            for{
                g.mu.Lock();pending:=g.current!=nil;g.mu.Unlock()
                if pending{break}
                if ctx.Err()!=nil{t.Fatal("missing ticket")}
                time.Sleep(time.Millisecond)
            }
            call:=func(ref string)int{
                msg:="janus-approval-v1|"+g.pin+"|"+action+"|"+ref+"|"+strconv.FormatInt(now,10)
                hash:=sha256.Sum256([]byte(msg))
                sig,_:=ecdsa.SignASN1(rand.Reader,key,hash[:])
                body,_:=json.Marshal(proof{Action:action,Ref:ref,Signature:base64.StdEncoding.EncodeToString(sig),Time:now})
                w:=httptest.NewRecorder()
                g.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(body)))
                return w.Code
            }
            if call(digest(stale))!=409{t.Fatal("wrong ticket accepted")}
            watchID:=(&pending{raw:raw}).watchID()
            ended:=make(chan int,1)
            go func(){ended<-watchStatus(g,watchID)}()
            if action=="cancel"{
                cancel()
                if (<-done).Action!=""{t.Fatal("decision after cancel")}
            }else{
                if call(digest(raw))!=204{t.Fatal("missing acknowledgement")}
                if q:=<-done;q.Action!=action||q.Ref!=digest(raw)||q.Signature==""{t.Fatal("receipt mismatch")}
            }
            if call(digest(raw))!=409{t.Fatal("replayed receipt")}
            select{
            case status:=<-ended:if status!=204{t.Fatal("wrong native watch result",status)}
            case <-time.After(time.Second):t.Fatal("native watch still pending")
            }
            g.mu.Lock();defer g.mu.Unlock()
            if g.current!=nil{t.Fatal("unexpected remote lease")}
        })
    }
}
