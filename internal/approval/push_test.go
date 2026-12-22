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
    "fmt"
    "net/http/httptest"
    "strings"
    "testing"
    "time"
)

func TestSignedPush(t *testing.T){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    dir:=t.TempDir()
    setup:=func(cert string)*Gate{
        gate,err:=New(pub,[]byte(cert));if err!=nil{t.Fatal(err)}
        if err=gate.EnablePush(dir,"unused");err!=nil{t.Fatal(err)}
        return gate
    }
    g:=setup("fixture")
    token:=strings.Repeat("af",32)
    ts:=time.Now().Unix()
    ref:=digest([]byte(token))
    sum:=sha256.Sum256([]byte(fmt.Sprintf("janus-approval-v1|%s|subscribe|%s|%d",g.pin,ref,ts)))
    sig,_:=ecdsa.SignASN1(rand.Reader,key,sum[:])
    body,_:=json.Marshal(proof{Action:"subscribe",Ref:ref,Signature:base64.StdEncoding.EncodeToString(sig),Time:ts})
    call:=func(v string)int{
        r:=httptest.NewRequest("POST","/v1/approval",bytes.NewReader(body))
        r.Header.Set("X-Janus-Device",v)
        w:=httptest.NewRecorder()
        g.ServeHTTP(w,r)
        return w.Code
    }
    if call(strings.Repeat("ab",32))!=400||call(token)!=204||call(token)!=409{t.Fatal("token binding or replay")}
    if setup("another").push.token!=""{t.Fatal("changed host retained subscription")}
    g=setup("fixture")
    if call(token)!=409{t.Fatal("restart accepted replay")}
    sent:=make(chan bool,1)
    g.push.send=func(ctx context.Context,v string,expires time.Time,_ string){
        sent<-v==token&&time.Until(expires)>115*time.Second
        <-ctx.Done()
    }
    ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
    defer cancel()
    done:=make(chan error,1)
    go func(){done<-g.Wait(ctx,cancel,Target{Database:"private"})}()
    select{case ok:=<-sent:if !ok{t.Fatal("routing")};case <-ctx.Done():t.Fatal("no notification")}
    cancel()
    if <-done==nil{t.Fatal("push conferred approval")}
}
