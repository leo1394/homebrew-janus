package sessionserve

import (
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "encoding/json"
    "net"
    "os"
    "sync/atomic"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestRemoteRestrictions(t *testing.T){
    s:=store.Store{Root:t.TempDir()}
    if err:=os.Chmod(s.Root,0700);err!=nil{t.Fatal(err)}
    p,a,_,err:=s.PrepareDatabase("mysql","test","localhost",3306,"sample","","verify")
    if err!=nil{t.Fatal(err)}
    p,err=s.RegisterDatabase(p,a)
    if err!=nil{t.Fatal(err)}
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    gate,_:=approval.New(pub,[]byte("test"))
    var reads atomic.Int32
    c,server:=net.Pipe()
    defer c.Close()
    c.SetDeadline(time.Now().Add(3*time.Second))
    done:=make(chan error,1)
    go func(){done<-ServeRemote(context.Background(),s,server,gate,p,"host","uid=1000","1",func()([]byte,error){reads.Add(1);return nil,nil})}()
    for _,sc:=range []scope{{Database:"other"},{Database:"sample",Access:"write"},{Database:"sample",Operations:[]string{"sql.delete"}}}{
        q:=leaseRequest{Resource:p.ID,Scope:sc}
        if err:=json.NewEncoder(c).Encode(map[string]any{"version":1,"requestID":"1","method":"session.request","parameters":q});err!=nil{t.Fatal(err)}
        var r struct{Response struct{Error string}}
        if err:=json.NewDecoder(c).Decode(&r);err!=nil||r.Response.Error!="approval_denied"{t.Fatal(err,r)}
    }
    c.Close()
    if err:=<-done;err!=nil||reads.Load()!=0{t.Fatal(err)}
    b:=&restrictedReader{}
    for _,e:=range []execution{{Operation:"sql.query",SQL:"SELECT * FROM other.items LIMIT 1"},{Operation:"sql.update"}}{
        if _,err:=b.Execute(context.Background(),e);err==nil{t.Fatal("scope")}
    }
}
