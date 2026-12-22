package approval

import (
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "net/http/httptest"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

func TestTransportModes(t *testing.T){
    const origin="https://relay.example"
    for _,c:=range []struct{setting,origin string;want Transport}{
        {"","",Private},{"",origin,Dual},{"private",origin,Private},
        {"dual",origin,Dual},{"relay",origin,RelayOnly},{"relay","",""},
        {"dual","",""},{"both",origin,""},{"PRIVATE",origin,""},
    }{
        got,err:=TransportPolicy(c.setting,c.origin)
        if got!=c.want||(err!=nil)!=(c.want==""){t.Fatal("transport",c.setting,got)}
    }
    probe:=func(h *Hub)int{
        w:=httptest.NewRecorder()
        h.ServeHTTP(w,httptest.NewRequest("HEAD","/v1/approval/transport",nil))
        if w.Body.Len()!=0{t.Fatal("probe disclosed data")}
        if w.Code==204&&(w.Header().Get("X-Janus-Transport")!=string(h.mode)||w.Header().Get("Cache-Control")!="no-store"){t.Fatal("probe policy")}
        return w.Code
    }
    dir:=t.TempDir()
    h,_:=NewHub(dir,"host","host.example:28443","",[]byte("leaf"),nil)
    if h.ConfigureTransport(Private,origin,filepath.Join(dir,"missing"),true)!=nil||h.transport!=nil||probe(h)!=204||h.openInvite(true)!=nil{t.Fatal("private leaked to relay")}
    if h.StartRelay(origin,"",true)==nil{t.Fatal("private bypass")}
    r,_:=NewHub(dir,"host","host.example:28443","",[]byte("leaf"),nil)
    if r.ConfigureTransport(RelayOnly,origin,filepath.Join(dir,"missing"),true)==nil||probe(r)!=403||r.openInvite(false)!=nil{t.Fatal("relay failed open")}
    r.transport,_=loadRelay(dir,origin)
    if r.openInvite(true)==nil{t.Fatal("relay invite blocked")}
    for _,path:=range []string{"/v1/pair","/v1/approval","/v1/approval/watch"}{
        w:=httptest.NewRecorder()
        r.ServeHTTP(w,httptest.NewRequest("POST",path,nil))
        if w.Code!=403{t.Fatal("private route enabled",path)}
    }
}

func TestDualHasOneNotification(t *testing.T){
    phone,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=phone.PublicKey.Bytes()
    h,err:=NewHub(t.TempDir(),"host","host.example:28443","",[]byte("leaf"),pub)
    if err!=nil{t.Fatal(err)}
    h.mode=Dual
    h.transport,err=loadRelay(h.dir,"https://relay.example")
    if err!=nil{t.Fatal(err)}
    g:=h.Gate()
    var count atomic.Int32
    delivered:=make(chan struct{},1)
    g.push=&subscription{token:strings.Repeat("a",64),send:func(context.Context,string,time.Time,string){
        if count.Add(1)==1{close(delivered)}
    }}
    ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
    defer cancel()
    done:=make(chan struct{})
    go func(){defer close(done);_=g.Wait(ctx,cancel,Target{Host:"host",Database:"example"})}()
    select{case <-delivered:case <-ctx.Done():t.Fatal("no notification")}
    for i:=0;i<2;i++{
        w:=httptest.NewRecorder()
        h.ServeHTTP(w,httptest.NewRequest("HEAD","/v1/approval/transport",nil))
        if w.Code!=204||w.Header().Get("X-Janus-Transport")!="dual"||len(h.routes())!=1||h.Gate()!=g{t.Fatal("dual route mismatch")}
    }
    if g.Wait(ctx,cancel,Target{Host:"host",Database:"example"})==nil{t.Fatal("duplicate")}
    cancel()
    <-done
    if count.Load()!=1{t.Fatal("duplicate notification")}
}
