package approvalapi

import (
    "bufio"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "net"
    "strconv"
    "testing"
    "time"
)

func TestCoreRequiresSignedTicketAndLiveTransport(t *testing.T){
    t.Run("mysql",func(t *testing.T){testCoreTicket(t,ReadScope)})
    t.Run("ssh",func(t *testing.T){testCoreTicket(t,SSHScope)})
}

func testCoreTicket(t *testing.T,scope string){
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    v,err:=NewVerifier(pub,[]byte("certificate"))
    if err!=nil{t.Fatal(err)}
    for _,event:=range []string{"approve","deny","wrong-ticket","expired","forged","disconnect"}{
        t.Run(event,func(t *testing.T){
            c,peer:=net.Pipe()
            defer peer.Close()
            v.dial=func(context.Context)(net.Conn,error){return c,nil}
            ctx,end:=context.WithTimeout(context.Background(),3*time.Second)
            defer end()
            result:=make(chan error,1)
            wait:=v.Wait
            if scope==SSHScope{wait=v.WaitSSH}
            go func(){result<-wait(ctx,end,Target{Host:"test",Database:"demo"})}()
            raw,err:=bufio.NewReader(peer).ReadBytes('\n')
            if err!=nil{t.Fatal(err)}
            var ticket Ticket
            if json.Unmarshal(raw,&ticket)!=nil||ticket.Scope!=scope||ticket.KeyID!=v.id||len(ticket.Challenge)!=64{t.Fatal("incomplete ticket")}
            now:=time.Now().Unix()
            q:=Proof{Action:"approve",Ref:hash(raw[:len(raw)-1]),Time:now}
            switch event{
            case "deny":q.Action="deny"
            case "wrong-ticket":q.Ref=hash([]byte("different"))
            case "expired":q.Time-=45
            }
            msg:=sha256.Sum256([]byte("janus-approval-v1|"+v.pin+"|"+q.Action+"|"+q.Ref+"|"+strconv.FormatInt(q.Time,10)))
            sig,_:=ecdsa.SignASN1(rand.Reader,key,msg[:])
            if event=="forged"{sig[0]^=1}
            q.Signature=base64.StdEncoding.EncodeToString(sig)
            if event=="disconnect"{peer.Close()}else if json.NewEncoder(peer).Encode(q)!=nil{t.Fatal("send proof")}
            if err:=<-result;(err==nil)!=(event=="approve"){t.Fatal("unexpected decision",err)}
            if event!="approve"{return}
            if ctx.Err()!=nil{t.Fatal("lease not live")}
            peer.Close()
            select{case <-ctx.Done():case <-time.After(time.Second):t.Fatal("lost plugin kept lease alive")}
        })
    }
}
