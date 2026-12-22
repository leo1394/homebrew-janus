package approval

import (
    "bytes"
    "context"
    "log"
    "crypto/ecdh"
    "crypto/ed25519"
    "crypto/hmac"
    "crypto/hpke"
    "crypto/sha256"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "errors"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/relay"
)

type relayKeys struct{
    Encryption,Signing []byte
    Token string
}

type relayState struct{
    origin string
    gateway ed25519.PrivateKey
    key hpke.PrivateKey
    signing ed25519.PrivateKey
    public,token string
    changed chan struct{}
    seen map[string]int64
}

func loadRelay(dir,origin string)(*relayState,error){
    if !relay.ValidOrigin(origin){return nil,denied}
    file:=filepath.Join(dir,"relay-identity")
    var k relayKeys
    data,err:=os.ReadFile(file)
    if errors.Is(err,os.ErrNotExist){
        key,err:=ecdh.P256().GenerateKey(rand.Reader)
        if err!=nil{return nil,err}
        _,signing,err:=ed25519.GenerateKey(rand.Reader)
        if err!=nil{return nil,err}
        k=relayKeys{key.Bytes(),signing.Seed(),relay.Token()}
        f,err:=os.OpenFile(file,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
        if err!=nil{return nil,err}
        err=json.NewEncoder(f).Encode(k)
        if f.Close()!=nil||err!=nil{return nil,denied}
    }else if err!=nil||relay.Decode(data,&k)!=nil{return nil,denied}
    if len(k.Signing)!=32||!relay.ValidToken(k.Token){return nil,denied}
    key,err:=ecdh.P256().NewPrivateKey(k.Encryption)
    if err!=nil{return nil,err}
    enc,err:=hpke.NewDHKEMPrivateKey(key)
    if err!=nil{return nil,err}
    return &relayState{origin:origin,key:enc,signing:ed25519.NewKeyFromSeed(k.Signing),
        public:base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),token:k.Token,
        changed:make(chan struct{},1),seen:map[string]int64{}},nil
}

// Opt in only at service startup. Private HTTP never depends on uplink liveness.
func(h *Hub)StartRelay(origin,node string,local bool)error{
    if h.mode==Private{return denied}
    if origin==""{return nil}
    seed,err:=os.ReadFile(node)
    if err!=nil||len(seed)!=32{return denied}
    s,err:=loadRelay(h.dir,origin)
    if err!=nil{return err}
    if h.gateway{
        if h.mode!=RelayOnly||local{return denied}
        s.gateway=ed25519.NewKeyFromSeed(seed)
        if h.gate!=nil{s.enableGateway(h.gate)}
    }
    h.attachRelay(s)
    link:=relay.Connector{Origin:origin,Local:local,Key:ed25519.NewKeyFromSeed(seed),
        Routes:h.routes,Changed:s.changed,Handle:h.exchange}
    if h.gateway{link.Enrolling=func()bool{
        h.mu.Lock()
        defer h.mu.Unlock()
        return h.pending!=nil
    }}
    go link.Run()
    return nil
}

func(s *relayState)enableGateway(g *Gate){
    g.gateway=func(ctx context.Context,ref string,deadline time.Time,preview string){
        if relay.PostNotice(ctx,s.origin,"notify",ref,s.gateway,deadline.Unix(),preview)!=nil&&ctx.Err()==nil{
            log.Print("gateway notification not confirmed")
        }
    }
}

func(s *relayState)confirm(invite,phone,device string)bool{
    ref:=relay.Hash(relay.Hash(invite)+"|"+phone+"|"+device)
    return relay.PostNotice(context.Background(),s.origin,"confirm",ref,s.gateway,time.Now().Unix()+30,"")==nil
}

func(h *Hub)attachRelay(s *relayState){
    if h.pairingID!=""{
        // A new public origin must not continue using the old broker's route.
        route:=hmac.New(sha256.New,[]byte(s.token))
        route.Write([]byte("janus-route-generation-v1|"+h.pairingID))
        s.token=base64.RawURLEncoding.EncodeToString(route.Sum(nil))
    }
    h.transport=s
}

func(s *relayState)notify(){
    select{case s.changed<-struct{}{}:default:}
}

func(h *Hub)routes()[]string{
    h.mu.Lock()
    defer h.mu.Unlock()
    var keys []string
    if h.gate!=nil&&!h.renew{keys=append(keys,relay.Hash(h.transport.token))}
    if p:=h.pending;p!=nil&&p.route!=""&&time.Now().Before(p.expires){keys=append(keys,p.route)}
    return keys
}

func(s *relayState)invite(p *invitation){
    token:=relay.Token()
    p.route=relay.Hash(token)
    p.value=strings.Join([]string{"J2",s.origin,s.public,base64.StdEncoding.EncodeToString(s.signing.Public().(ed25519.PublicKey)),
        token,p.value,strconv.FormatInt(p.expires.Unix(),10)},"|")
    if s.gateway!=nil{
        node:=base64.StdEncoding.EncodeToString(s.gateway.Public().(ed25519.PublicKey))
        p.value="J3|"+p.value[3:]+"|"+node
    }
    s.notify()
}

type relayQuery struct{
    Operation string
    Body,ReplyKey []byte
    Watch,Device string
    Time int64
}

type relayResult struct{
    Code int
    Body []byte
    Platform,Watch,Token string
    PreviewKey string `json:",omitempty"`
}

// HPKE binds each direction to the configured origin, route and request.
// A fresh phone reply key is inside the sealed request. Only the original
// requester can read the receipt, even if a transport forwards a duplicate.
func(h *Hub)exchange(route,id string,box []byte)[]byte{
    s:=h.transport
    if !relay.ValidToken(id)||len(box)>8192{return nil}
    context:=s.origin+"|"+route+"|"+id
    data,err:=hpke.Open(s.key,hpke.HKDFSHA256(),hpke.AES256GCM(),[]byte("janus-request-v2|"+context),box)
    var q relayQuery
    if err!=nil||relay.Decode(data,&q)!=nil||len(q.Body)>2048{return nil}
    peer,err:=ecdh.P256().NewPublicKey(q.ReplyKey)
    if err!=nil{return nil}
    pk,err:=hpke.NewDHKEMPublicKey(peer)
    if err!=nil{return nil}
    path:=""
    switch q.Operation{
    case "probe":
        // Prove end-to-end reachability without entering Gate, fetching an
        // application, triggering APNs or disclosing the pending state.
        if len(q.Body)!=0||q.Watch!=""||q.Device!=""{return nil}
    case "pair":path="/v1/pair"
    case "approval":path="/v1/approval"
    case "watch":path="/v1/approval/watch"
    default:return nil
    }
    if !h.admit(route,id,q.Operation,q.Time){return nil}
    w:=httptest.NewRecorder()
    if q.Operation=="probe"{
        w.WriteHeader(204)
    }else{
        req:=httptest.NewRequest("POST",path,bytes.NewReader(q.Body))
        // Reuse the otherwise empty watch slot to keep older strict v2 decoders compatible.
        if q.Operation!="watch"&&q.Watch=="preview-v1"{req.Header.Set("X-Janus-Preview","v1")}else{req.Header.Set("X-Janus-Watch",q.Watch)}
        req.Header.Set("X-Janus-Device",q.Device)
        h.serve(w,req,route)
    }
    reply:=relayResult{Code:w.Code,Body:w.Body.Bytes(),Platform:w.Header().Get("X-Janus-Platform"),Watch:w.Header().Get("X-Janus-Watch")}
    reply.PreviewKey=w.Header().Get("X-Janus-Preview-Key")
    if q.Operation=="pair"&&w.Code==200{reply.Token=s.token}
    if reply.Body==nil{reply.Body=[]byte{}}
    raw,err:=json.Marshal(reply)
    if err!=nil||len(raw)>32000{return nil}
    info:=[]byte("janus-response-v2|"+context+"|"+relay.Hash(string(box)))
    sealed,err:=hpke.Seal(pk,hpke.HKDFSHA256(),hpke.AES256GCM(),info,raw)
    if err!=nil{return nil}
    signature:=ed25519.Sign(s.signing,append(info,sealed...))
    return append(signature,sealed...)
}

func(h *Hub)admit(route,id,op string,ts int64)bool{
    h.mu.Lock()
    defer h.mu.Unlock()
    now:=time.Now().Unix()
    if ts<now-30||ts>now+30{return false}
    s:=h.transport
    if op=="pair"{
        p:=h.pending
        if p==nil||p.route==""||p.route!=route||!time.Now().Before(p.expires){return false}
    }else if route!=relay.Hash(s.token)||h.gate==nil||h.renew{return false}
    for key,end:=range s.seen{if end<now{delete(s.seen,key)}}
    if _,ok:=s.seen[id];ok||len(s.seen)>=512{return false}
    s.seen[id]=ts+30
    return true
}
