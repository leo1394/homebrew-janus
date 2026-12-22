package relay

import (
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "io"
    "net/http"
    "net/http/httptest"
    "sync/atomic"
    "testing"
    "time"
)

func TestNotificationDowngrade(t *testing.T){
    pub,key,_:=ed25519.GenerateKey(rand.Reader)
    for _,status:=range []int{400,403,409,502}{
        var calls atomic.Int32
        s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
            var n Notice
            b,_:=io.ReadAll(r.Body)
            if Decode(b,&n)!=nil||!ed25519.Verify(pub,n.Message("http://"+r.Host,"notify"),n.Signature){t.Error("invalid envelope")}
            if calls.Add(1)==1{
                if n.Preview==""{t.Error("no preview")}
                w.WriteHeader(status)
                return
            }
            var legacy struct{Node,Signature []byte;Ref string;Time int64}
            if Decode(b,&legacy)!=nil||legacy.Ref!=Hash("test"){t.Error("incompatible downgrade")}
            w.WriteHeader(204)
        }))
        err:=PostNotice(context.Background(),s.URL,"notify",Hash("test"),key,time.Now().Unix()+90,"preview")
        s.Close()
        if status==400{
            if err!=nil||calls.Load()!=2{t.Fatal("old gateway fallback")}
        }else if err==nil||calls.Load()!=1{t.Fatal("retried a rejected or ambiguous delivery")}
    }
}
