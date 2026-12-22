package approval

import (
    "bytes"
    "context"
    "crypto/ecdh"
    "crypto/ecdsa"
    "crypto/ed25519"
    "crypto/elliptic"
    "crypto/hpke"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "strconv"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/relay"
)

func TestRelayPairAndList(t *testing.T){
    root:=t.TempDir()
    phone,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    raw,_:=phone.PublicKey.Bytes()
    pub:=base64.StdEncoding.EncodeToString(raw)
    sign:=func(message string)string{
        sum:=sha256.Sum256([]byte(message))
        sig,_:=ecdsa.SignASN1(rand.Reader,phone,sum[:])
        return base64.StdEncoding.EncodeToString(sig)
    }
    h,err:=NewHub(root,"Builder","builder.test:28443","",[]byte("leaf"),raw)
    if err!=nil{t.Fatal(err)}
    original:=h.Gate()
    if h.openInvite(true)!=nil{t.Fatal("relay unexpectedly enabled")}
    h.transport,err=loadRelay(root,"https://example.org:10000/janus-relay")
    if err!=nil{t.Fatal(err)}
    p:=h.openInvite(true)
    fields:=strings.Split(p.value,"|")
    if len(fields)!=7||p.route!=relay.Hash(fields[4])||len(h.routes())!=2{t.Fatal("invitation")}
    hostKey,_:=base64.StdEncoding.DecodeString(fields[2])
    host,_:=ecdh.P256().NewPublicKey(hostKey)
    pk,_:=hpke.NewDHKEMPublicKey(host)
    signing,_:=base64.StdEncoding.DecodeString(fields[3])
    send:=func(route,op string,body []byte)relayResult{
        t.Helper()
        key,_:=ecdh.P256().GenerateKey(rand.Reader)
        q:=relayQuery{Operation:op,Body:body,ReplyKey:key.PublicKey().Bytes(),Time:time.Now().Unix()}
        if op=="approval"{q.Watch="preview-v1"}
        encoded,_:=json.Marshal(q)
        id:=relay.Token()
        ctx:=fields[1]+"|"+route+"|"+id
        box,err:=hpke.Seal(pk,hpke.HKDFSHA256(),hpke.AES256GCM(),[]byte("janus-request-v2|"+ctx),encoded)
        if err!=nil{t.Fatal(err)}
        if h.exchange(route,relay.Token(),box)!=nil{t.Fatal("wrong id")}
        reply:=h.exchange(route,id,box)
        if len(reply)<145||h.exchange(route,id,box)!=nil{t.Fatal("missing reply or replay accepted")}
        info:=[]byte("janus-response-v2|"+ctx+"|"+relay.Hash(string(box)))
        if !ed25519.Verify(signing,append(info,reply[64:]...),reply[:64]){t.Fatal("invalid receipt")}
        private,_:=hpke.NewDHKEMPrivateKey(key)
        clear,err:=hpke.Open(private,hpke.HKDFSHA256(),hpke.AES256GCM(),info,reply[64:])
        var r relayResult
        if err!=nil||json.Unmarshal(clear,&r)!=nil{t.Fatal("open")}
        return r
    }
    body,_:=json.Marshal(map[string]string{"Invite":p.value,"Phone":pub,"Signature":sign("janus-pair-v1|"+p.value+"|"+pub+"|")})
    w:=httptest.NewRecorder()
    h.ServeHTTP(w,httptest.NewRequest("POST","/v1/pair",bytes.NewReader(body)))
    if w.Code!=409{t.Fatal("relay invite usable privately")}
    result:=send(p.route,"pair",body)
    if result.Code!=200||!relay.ValidToken(result.Token)||result.Token==fields[4]||h.Gate()!=original||len(h.routes())!=1{
        t.Fatal("failed to pair in place")
    }
    query:=proof{Action:"list",Time:time.Now().Unix(),Ref:relay.Hash("list")}
    query.Signature=sign("janus-approval-v1|"+original.pin+"|list|"+query.Ref+"|"+strconv.FormatInt(query.Time,10))
    list,_:=json.Marshal(query)
    empty:=send(relay.Hash(result.Token),"approval",list)
    if empty.Code!=204||len(empty.PreviewKey)!=44||result.PreviewKey!=""{t.Fatal("preview opt-in")}
    w=httptest.NewRecorder()
    h.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(list)))
    if w.Code!=409{t.Fatal("private and relay did not share replay protection")}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
    defer cancel()
    ready:=make(chan struct{})
    done:=make(chan error,1)
    go func(){done<-original.WaitReady(ctx,cancel,Target{Host:"Builder",Database:"synthetic"},ready)}()
    select{case <-ready:case <-ctx.Done():t.Fatal("gate not ready")}
    signed:=func(action,ref string)[]byte{
        q:=proof{Action:action,Ref:ref,Time:time.Now().Unix()}
        q.Signature=sign("janus-approval-v1|"+original.pin+"|"+action+"|"+ref+"|"+strconv.FormatInt(q.Time,10))
        b,_:=json.Marshal(q)
        return b
    }
    route:=relay.Hash(result.Token)
    probe:=send(route,"probe",nil)
    if probe.Code!=204||len(probe.Body)!=0||probe.Watch!=""||probe.Token!=""||probe.Platform!=""{t.Fatal("probe disclosed state")}
    ticket:=send(route,"approval",signed("list",relay.Hash("pending")))
    var env struct{State string;Ticket []byte}
    if ticket.PreviewKey!=empty.PreviewKey||ticket.Code!=200||len(ticket.Watch)!=64||json.Unmarshal(ticket.Body,&env)!=nil||env.State!="pending"{t.Fatal("missing ticket")}
    ref:=digest(env.Ticket)
    approve:=signed("approve",ref)
    if send(route,"approval",approve).Code!=204||<-done!=nil{t.Fatal("relay approval failed")}
    w=httptest.NewRecorder()
    h.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",bytes.NewReader(approve)))
    if w.Code!=409||watchStatus(original,ticket.Watch)!=204{t.Fatal("duplicate approval or stale watch")}
    if send(route,"approval",signed("revoke",ref)).Code!=204||ctx.Err()==nil{t.Fatal("relay revocation failed")}
    restored,err:=loadRelay(root,fields[1])
    if err!=nil||restored.public!=fields[2]||restored.token!=result.Token{t.Fatal("identity not durable")}
    // Changing only the relay origin must suspend both routes until a
    // fresh J2 invitation is signed by the original phone.
    id:=relay.Token()
    reopen:=func()*Hub{
        hub,e:=NewHub(root,"Builder","builder.test:28443","",[]byte("leaf"),raw)
        if e!=nil||hub.RequirePairing(id,"builder.test:28443")!=nil{t.Fatal("reopen failed")}
        state,e:=loadRelay(root,"https://new.example")
        if e!=nil{t.Fatal(e)}
        hub.mode=Dual
        hub.attachRelay(state)
        return hub
    }
    h=reopen()
    if h.Gate()!=nil||len(h.routes())!=0||h.begin()!=nil||h.admit(route,relay.Token(),"probe",time.Now().Unix()){t.Fatal("old transport still registered")}
    p=h.openInvite(true)
    fields=strings.Split(p.value,"|")
    if fields[1]!="https://new.example"||len(h.routes())!=1{t.Fatal("new invitation not ready")}
    body,_=json.Marshal(map[string]string{"Invite":p.value,"Phone":pub,"Signature":sign("janus-pair-v1|"+p.value+"|"+pub+"|")})
    replacement:=send(p.route,"pair",body)
    if replacement.Code!=200||!relay.ValidToken(replacement.Token)||replacement.Token==result.Token||h.NeedsPairing(){t.Fatal("failed to renew relay")}
    h=reopen()
    if h.Gate()==nil||len(h.routes())!=1||h.routes()[0]!=relay.Hash(replacement.Token)||h.admit(route,relay.Token(),"probe",time.Now().Unix()){t.Fatal("stale relay token reused")}
    if send(relay.Hash(replacement.Token),"approval",signed("list",relay.Hash("new"))).Code!=204{t.Fatal("new route unavailable")}

}

func TestGatewayPairingRequiresAdminAndNode(t *testing.T){
    dir:=t.TempDir()
    node,key,_:=ed25519.GenerateKey(rand.Reader)
    phone,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    raw,_:=phone.PublicKey.Bytes()
    public:=base64.StdEncoding.EncodeToString(raw)
    device:=relay.Hash("synthetic-token")
    h,err:=NewGatewayHub(dir,"MacRunner",node)
    if err!=nil{t.Fatal(err)}
    h.mode=RelayOnly
    generation:=relay.Token()
    if h.RequirePairing(generation,"")!=nil{t.Fatal("pairing generation")}
    var origin string
    allowed:=make(chan string,1)
    sent:=make(chan string,2)
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        var n relay.Notice
        event:=strings.TrimPrefix(r.URL.Path,"/v3/")
        if json.NewDecoder(r.Body).Decode(&n)!=nil||!bytes.Equal(n.Node,node)||!ed25519.Verify(node,n.Message(origin,event),n.Signature){w.WriteHeader(403);return}
        switch event{
        case "confirm":
            select{case want:=<-allowed:if n.Ref!=want{w.WriteHeader(403);return};default:w.WriteHeader(403);return}
        case "notify":sent<-n.Ref
        default:w.WriteHeader(404);return
        }
        w.WriteHeader(204)
    }))
    defer server.Close()
    origin=server.URL
    old:=http.DefaultTransport
    http.DefaultTransport=server.Client().Transport
    defer func(){http.DefaultTransport=old}()
    h.transport,err=loadRelay(dir,origin)
    if err!=nil{t.Fatal(err)}
    h.transport.gateway=key
    invitation:=h.openInvite(true)
    if invitation==nil||!strings.HasPrefix(invitation.value,"J3|")||!strings.HasSuffix(invitation.value,"|"+base64.StdEncoding.EncodeToString(node)+"|MacRunner"){t.Fatal("invalid gateway invitation")}
    sum:=sha256.Sum256([]byte("janus-pair-v1|"+invitation.value+"|"+public+"|"+device))
    sig,_:=ecdsa.SignASN1(rand.Reader,phone,sum[:])
    body,_:=json.Marshal(map[string]string{"Invite":invitation.value,"Device":device,"Phone":public,"Signature":base64.StdEncoding.EncodeToString(sig)})
    claim:=func()int{
        w:=httptest.NewRecorder()
        h.serve(w,httptest.NewRequest("POST","/v1/pair",bytes.NewReader(body)),invitation.route)
        return w.Code
    }
    if claim()!=403||h.Gate()!=nil{t.Fatal("unapproved phone registered")}
    allowed<-relay.Hash(relay.Hash(invitation.value)+"|"+digest(raw)+"|"+device)
    if claim()!=200||claim()!=409||h.Gate()==nil||h.Gate().push!=nil{t.Fatal("registration")}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
    defer cancel()
    done:=make(chan struct{})
    go func(){h.Gate().Wait(ctx,cancel,Target{Host:"MacRunner",Database:"synthetic"});close(done)}()
    select{case ref:=<-sent:if len(ref)!=64{t.Fatal("bad ref")};case <-ctx.Done():t.Fatal("missing notification")}
    cancel()
    <-done
    restarted,err:=NewGatewayHub(dir,"MacRunner",node)
    if err!=nil||restarted.RequirePairing(generation,"")!=nil||restarted.NeedsPairing(){t.Fatal("lost pairing")}
    if restarted.RequirePairing(relay.Token(),"")!=nil||restarted.Gate()!=nil{t.Fatal("old pairing remains usable after changing origin")}
}
