package approval

import (
    "context"
    "crypto/ecdsa"
    "crypto/rand"
    "crypto/sha256"
    "crypto/subtle"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "runtime"
    "strings"
    "sync"
    "time"
)

type invitation struct{
    value,route string
    expires time.Time
    done chan struct{}
}

// Only the root peer of the systemd socket can open a pairing window.
// An existing gate is never replaced, including during active leases.
type Hub struct{
    mu sync.Mutex
    gate *Gate
    transport *relayState
    mode Transport
    pending *invitation
    pairingID,previousEndpoint string
    renew,gateway bool
    dir,host,endpoint,relay string
    cert []byte
}

func NewHub(dir,host,endpoint,relay string,cert,configured []byte)(*Hub,error){
    h:=&Hub{dir:dir,host:host,endpoint:endpoint,relay:relay,cert:cert}
    saved,err:=os.ReadFile(filepath.Join(dir,"paired-phone"))
    if err!=nil&&!errors.Is(err,os.ErrNotExist){return nil,err}
    if err==nil{
        if len(saved)==0||len(configured)>0&&subtle.ConstantTimeCompare(saved,configured)!=1{return nil,denied}
        configured=saved
    }
    if len(configured)>0{
        h.gate,err=h.newGate(configured)
        if err!=nil{return nil,err}
    }else if endpoint==""{return nil,denied}
    return h,nil
}

// A gateway-only host pins its node public key, never a synthetic TLS certificate.
func NewGatewayHub(dir,host string,node []byte)(*Hub,error){
    if len(node)!=32{return nil,denied}
    endpoint:="node-"+digest(node)[:24]+".invalid:443"
    h,err:=NewHub(dir,host,endpoint,"",node,nil)
    if err!=nil{return nil,err}
    h.gateway=true
    return h,nil
}

func hostPlatform(goos,release string)string{
    if goos=="darwin"{return "macos"}
    if goos!="linux"{return goos}
    for _,line:=range strings.Split(release,"\n"){
        if id,ok:=strings.CutPrefix(line,"ID=");ok{
            switch strings.Trim(strings.TrimSpace(id),"\"'"){
            case "ubuntu":return "ubuntu"
            case "harmonyos","openharmony":return "harmonyos"
            }
        }
    }
    return "linux"
}

func(h *Hub)newGate(phone []byte)(*Gate,error){
    g,err:=New(phone,h.cert)
    if err!=nil{return nil,err}
    var release []byte
    if runtime.GOOS=="linux"{release,_=os.ReadFile("/etc/os-release")}
    g.platform=hostPlatform(runtime.GOOS,string(release))
    if h.endpoint!=""{
        g.route=digest([]byte("janus-route-v1|"+h.endpoint+"|"+g.pin+"|"+g.keyID))[:32]
        g.loadPreview(h.dir)
    }
    if h.relay!=""{
        if err=g.EnablePush(h.dir,h.relay);err!=nil{return nil,err}
    }
    return g,nil
}

// Called before opening any listeners or starting the relay. Keep the
// trusted key so that a fresh invitation cannot replace the original phone.
func(h *Hub)RequirePairing(id,previous string)error{
    if id==""{return nil}
    h.pairingID,h.previousEndpoint=id,previous
    if h.gate==nil{return nil}
    data,err:=os.ReadFile(filepath.Join(h.dir,"paired-transport"))
    if err!=nil&&!os.IsNotExist(err){return err}
    h.renew=string(data)!=h.pairingStamp()
    return nil
}

func(h *Hub)pairingStamp()string{
    return digest([]byte("janus-pairing-v1|"+h.pairingID+"|"+h.endpoint+"|"+h.gate.pin+"|"+h.gate.keyID))
}

func(h *Hub)confirmPairing()error{
    if h.pairingID==""{return nil}
    f,err:=os.CreateTemp(h.dir,".pairing-")
    if err!=nil{return err}
    defer os.Remove(f.Name())
    _,err=f.WriteString(h.pairingStamp())
    if e:=f.Close();e!=nil{return e}
    if err!=nil{return err}
    if err=os.Rename(f.Name(),filepath.Join(h.dir,"paired-transport"));err!=nil{return err}
    h.renew=false
    return nil
}

func(h *Hub)NeedsPairing()bool{
    h.mu.Lock()
    defer h.mu.Unlock()
    return h.renew||h.gate==nil
}

func(h *Hub)Gate()*Gate{
    h.mu.Lock()
    defer h.mu.Unlock()
    if h.renew{return nil}
    return h.gate
}

func(h *Hub)begin()*invitation{return h.openInvite(false)}

func(h *Hub)openInvite(public bool)*invitation{
    h.mu.Lock()
    defer h.mu.Unlock()
    if h.renew&&h.mode==Dual&&!public{return nil}
    if h.endpoint==""||h.pending!=nil||public&&h.transport==nil||!public&&h.mode==RelayOnly{return nil}
    var nonce [24]byte
    rand.Read(nonce[:])
    value:="janus://pair/"+h.endpoint+"/"+digest(h.cert)+"/"+base64.RawURLEncoding.EncodeToString(nonce[:])
    h.pending=&invitation{value:value,expires:time.Now().Add(3*time.Minute),done:make(chan struct{})}
    if public{
        h.transport.invite(h.pending)
        if h.gateway{h.pending.value+="|"+h.host}
    }
    return h.pending
}

func(h *Hub)end(p *invitation){
    h.mu.Lock()
    defer h.mu.Unlock()
    if h.pending==p{h.pending=nil;if p.route!=""{h.transport.notify()}}
}

func(h *Hub)PairTerminal(c net.Conn){
    defer c.Close()
    c.SetDeadline(time.Now().Add(5*time.Second))
    var request [5]byte
    if _,err:=io.ReadFull(c,request[:]);err!=nil||string(request[:])!="PAIR\n"&&string(request[:])!="RELY\n"{return}
    p:=h.openInvite(string(request[:])=="RELY\n")
    if p==nil{fmt.Fprintln(c,"unavailable");return}
    defer h.end(p)
    c.SetDeadline(p.expires)
    if _,err:=fmt.Fprintln(c,p.value);err!=nil{return}
    ctx,cancel:=context.WithDeadline(context.Background(),p.expires)
    defer cancel()
    go func(){var b [1]byte;_,_=c.Read(b[:]);h.end(p);cancel()}()
    select{
    case <-p.done:fmt.Fprintln(c,"paired")
    case <-ctx.Done():
    }
}

func(h *Hub)ServeHTTP(w http.ResponseWriter,r *http.Request){
    h.privateHTTP(w,r)
}

func(h *Hub)serve(w http.ResponseWriter,r *http.Request,route string){
    if r.URL.Path!="/v1/pair"{
        g:=h.Gate()
        if g==nil{w.WriteHeader(403);return}
        g.ServeHTTP(w,r)
        return
    }
    w.Header().Set("Cache-Control","no-store")
    if r.Method!="POST"{w.WriteHeader(405);return}
    var q struct{Invite,Phone,Device,Signature string}
    d:=json.NewDecoder(http.MaxBytesReader(w,r.Body,2048))
    d.DisallowUnknownFields()
    if d.Decode(&q)!=nil||d.Decode(&struct{}{})!=io.EOF||q.Device!=""&&!ValidToken(q.Device){w.WriteHeader(400);return}
    h.mu.Lock()
    defer h.mu.Unlock()
    p:=h.pending
    if p==nil||p.route!=route||!time.Now().Before(p.expires)||subtle.ConstantTimeCompare([]byte(q.Invite),[]byte(p.value))!=1{w.WriteHeader(409);return}
    phone,err:=base64.StdEncoding.DecodeString(q.Phone)
    if err!=nil||h.gate!=nil&&h.gate.keyID!=digest(phone){w.WriteHeader(403);return}
    candidate,err:=New(phone,h.cert)
    if err!=nil{w.WriteHeader(403);return}
    signature,err:=base64.StdEncoding.DecodeString(q.Signature)
    sum:=sha256.Sum256([]byte("janus-pair-v1|"+p.value+"|"+q.Phone+"|"+q.Device))
    if err!=nil||!ecdsa.VerifyASN1(candidate.key,sum[:],signature){w.WriteHeader(403);return}
    if h.gateway&&(route==""||len(q.Device)!=64||!h.transport.confirm(p.value,candidate.keyID,q.Device)){w.WriteHeader(403);return}
    if h.gate==nil{
        g,e:=h.newGate(phone)
        if e!=nil{w.WriteHeader(500);return}
        f,e:=os.CreateTemp(h.dir,".phone-")
        if e!=nil{w.WriteHeader(500);return}
        defer os.Remove(f.Name())
        _,e=f.Write(phone)
        if f.Close()!=nil||e!=nil||os.Link(f.Name(),filepath.Join(h.dir,"paired-phone"))!=nil{w.WriteHeader(500);return}
        if h.gateway{h.transport.enableGateway(g)}
        h.gate=g
        h.renew=h.pairingID!=""
    }
    if h.renew&&h.confirmPairing()!=nil{w.WriteHeader(500);return}
    h.pending=nil
    if route!=""{h.transport.notify()}
    bound:=false
    if h.gateway{bound=q.Device!=digest(nil)}else if q.Device!=""{
        g:=h.gate
        g.mu.Lock()
        if g.push!=nil{bound=g.push.save(q.Device,time.Now().Unix())==nil}
        g.mu.Unlock()
    }
    h.gate.mu.Lock()
    h.gate.offerPreview(w,r)
    h.gate.mu.Unlock()
    close(p.done)
    w.Header().Set("X-Janus-Platform",h.gate.platform)
    w.Header().Set("Content-Type","application/json")
    _=json.NewEncoder(w).Encode(struct{Host string;Notifications bool;PreviousEndpoint string}{h.host,bound,h.previousEndpoint})
}
