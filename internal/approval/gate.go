// Package approval binds a single phone decision to one live service connection.
package approval

import (
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "crypto/subtle"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "log"
    "net/http"
    "strconv"
    "sync"
    "time"
    "net"
    "bufio"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

var denied = errors.New("approval_denied")

type Target = api.Target
type Ticket = api.Ticket

type pending struct {
    ctx context.Context
    cancel context.CancelFunc
    ready chan struct{}
    raw []byte
    state string
    deadline time.Time
    timer *time.Timer
    receipt *proof
}

type Gate struct {
    mu sync.Mutex
    key *ecdsa.PublicKey
    pin, keyID string
    current *pending
    seen map[string]int64
    next time.Time
    push *subscription
    gateway func(context.Context,string,time.Time,string)
    previewPath string
    previewKey []byte
    route string
    platform string
}

func(g *Gate) KeyID()string{return g.keyID}

func digest(b []byte) string {
    h:=sha256.Sum256(b)
    return hex.EncodeToString(h[:])
}

func New(phone, certificate []byte)(*Gate,error){
    x,y:=elliptic.Unmarshal(elliptic.P256(),phone)
    if x==nil||len(certificate)==0{return nil,denied}
    return &Gate{key:&ecdsa.PublicKey{Curve:elliptic.P256(),X:x,Y:y},pin:digest(certificate),keyID:digest(phone),seen:make(map[string]int64)},nil
}

// The caller owns cancel and must cancel on disconnect, including while waiting.
func(g *Gate) Wait(ctx context.Context,cancel context.CancelFunc,t Target)error{
    return g.WaitReady(ctx,cancel,t,nil)
}

// WaitReady signals when the application may fetch the pending ticket.
func(g *Gate) WaitReady(ctx context.Context,cancel context.CancelFunc,t Target,ready chan<- struct{})error{
    now:=time.Now()
    var nonce [32]byte
    rand.Read(nonce[:])
    deadline:=now.Add(120*time.Second)
    raw,_:=json.Marshal(Ticket{Target:t,HostPin:g.pin,KeyID:g.keyID,Challenge:hex.EncodeToString(nonce[:]),Expires:deadline.Unix(),Scope:api.ReadScope})
    return g.wait(ctx,cancel,raw,deadline,ready,nil)
}

// ConnectionProof forwards one signed decision. The native verifier owns
// both the challenge and the connection. No remote lease is created.
func(g *Gate) ConnectionProof(ctx context.Context,host string,raw []byte)(proof,error){
    var t struct{
        Ticket
        DeviceID,PolicyRevision,Mode string
        Threshold,Voters int
    }
    d:=json.NewDecoder(bytes.NewReader(raw))
    d.DisallowUnknownFields()
    now:=time.Now().Unix()
    if len(raw)>4096||d.Decode(&t)!=nil||d.Decode(&struct{}{})!=io.EOF||
        t.Host!=host||t.HostPin!=g.pin||t.KeyID!=g.keyID||t.Expires<=now||t.Expires>now+120||
        len(t.Challenge)!=64||t.Device==""||t.Address==""||t.Actor!="Janus · macOS"||
        t.Database==""||t.Revision==""{return proof{},denied}
    switch t.Scope{
    case "允许本机 Agent 只读访问，写入需另行授权","允许本机 Agent 只读访问当前 PostgreSQL 数据库","允许完整 SSH 交互终端访问","允许建立 Agent SSH 传输，应用身份验证仍须单独完成":
    default:return proof{},denied
    }
    if _,err:=hex.DecodeString(t.Challenge);err!=nil{return proof{},denied}
    var receipt proof
    err:=g.wait(ctx,nil,raw,time.Unix(t.Expires,0),nil,&receipt)
    return receipt,err
}

func(g *Gate) wait(ctx context.Context,cancel context.CancelFunc,raw []byte,deadline time.Time,ready chan<- struct{},receipt *proof)error{
    g.mu.Lock()
    now:=time.Now()
    if ctx.Err()!=nil||!now.Before(deadline)||now.Before(g.next)||g.current!=nil&&g.current.ctx.Err()==nil{g.mu.Unlock();return denied}
    p:=&pending{ctx:ctx,cancel:cancel,ready:make(chan struct{}),raw:raw,state:"pending",deadline:deadline,receipt:receipt}
    g.current=p
    g.next=now.Add(5*time.Second)
    if g.gateway!=nil{
        delivery,stop:=context.WithTimeout(ctx,8*time.Second)
        defer stop()
        go g.gateway(delivery,digest(raw),deadline,g.sealPreview(raw))
    }else if g.push!=nil&&g.push.token!=""{
        delivery,stop:=context.WithTimeout(ctx,8*time.Second)
        defer stop()
        go g.push.send(delivery,g.push.token,deadline,g.sealPreview(raw))
    }
    g.mu.Unlock()
    if ready!=nil{close(ready)}
    log.Printf("approval requested ref=%s",digest(raw)[:16])
    context.AfterFunc(ctx,func(){
        g.mu.Lock()
        defer g.mu.Unlock()
        if p.timer!=nil{p.timer.Stop()}
        if g.current==p{g.current=nil}
    })
    timer:=time.NewTimer(time.Until(deadline));defer timer.Stop()
    select{
    case <-ctx.Done():
    case <-timer.C:
    case <-p.ready:
    }
    g.mu.Lock()
    defer g.mu.Unlock()
    if g.current!=p{return denied}
    if receipt!=nil&&cancel==nil{
        g.current=nil
        if ctx.Err()!=nil||p.state!="answered"{return denied}
        return nil
    }
    if ctx.Err()!=nil{return denied}
    if p.state!="authorized"{g.current=nil;return denied}
    return nil
}

type proof = api.Proof

// Only a signed list response discloses this per-ticket capability. It cannot
// authorize a decision, fetch a ticket, or follow the next request.
func(p *pending)watchID()string{
    return digest(append([]byte("janus-watch-v1|"),p.raw...))
}

func(g *Gate) watch(w http.ResponseWriter,r *http.Request){
    id:=r.Header.Get("X-Janus-Watch")
    if len(id)!=64{w.WriteHeader(400);return}
    g.mu.Lock()
    p:=g.current
    if p==nil||p.state!="pending"||p.ctx.Err()!=nil||subtle.ConstantTimeCompare([]byte(id),[]byte(p.watchID()))!=1{
        g.mu.Unlock()
        w.WriteHeader(204)
        return
    }
    deadline:=p.deadline
    g.mu.Unlock()
    // Leave headroom for the HTTP server's five-second write timeout.
    timer:=time.NewTimer(min(3*time.Second,time.Until(deadline)))
    defer timer.Stop()
    select{
    case <-r.Context().Done():return
    case <-p.ctx.Done():
    case <-p.ready:
    case <-timer.C:
    }
    g.mu.Lock()
    active:=g.current==p&&p.ctx.Err()==nil&&p.state=="pending"&&time.Now().Before(deadline)
    g.mu.Unlock()
    if active{w.WriteHeader(202);return}
    w.WriteHeader(204)
}

func(g *Gate) ServeHTTP(w http.ResponseWriter,r *http.Request){
    w.Header().Set("Cache-Control","no-store")
    if r.Method=="POST"&&r.URL.Path=="/v1/approval/watch"{g.watch(w,r);return}
    if r.Method!="POST"||r.URL.Path!="/v1/approval"{w.WriteHeader(404);return}
    var q proof
    d:=json.NewDecoder(http.MaxBytesReader(w,r.Body,2048))
    d.DisallowUnknownFields()
    now:=time.Now().Unix()
    if d.Decode(&q)!=nil||d.Decode(&struct{}{})!=io.EOF||q.Time<now-30||q.Time>now+30||len(q.Ref)!=64{
        w.WriteHeader(400);return
    }
    if _,err:=hex.DecodeString(q.Ref);err!=nil{w.WriteHeader(400);return}
    msg:="janus-approval-v1|"+g.pin+"|"+q.Action+"|"+q.Ref+"|"+strconv.FormatInt(q.Time,10)
    sig,err:=base64.StdEncoding.DecodeString(q.Signature)
    sum:=sha256.Sum256([]byte(msg))
    if err!=nil||!ecdsa.VerifyASN1(g.key,sum[:],sig){w.WriteHeader(403);return}
    g.mu.Lock()
    defer g.mu.Unlock()
    p:=g.current
    if q.Action=="subscribe"{
        g.subscribe(w,r,r.Header.Get("X-Janus-Device"),q)
        return
    }
    if q.Action=="list"{
        for k,end:=range g.seen{if end<now{delete(g.seen,k)}}
        if _,ok:=g.seen[q.Ref];ok||len(g.seen)>=128{w.WriteHeader(409);return}
        g.seen[q.Ref]=q.Time+30
        g.offerPreview(w,r)
        if g.platform!=""{w.Header().Set("X-Janus-Platform",g.platform)}
        if p==nil||p.ctx.Err()!=nil{w.WriteHeader(204);return}
        if p.state=="pending"{w.Header().Set("X-Janus-Watch",p.watchID())}
        w.Header().Set("Content-Type","application/json")
        _=json.NewEncoder(w).Encode(map[string]any{"State":p.state,"Ticket":p.raw})
        return
    }
    if p==nil||p.ctx.Err()!=nil||q.Ref!=digest(p.raw)||time.Now().After(p.deadline){w.WriteHeader(409);return}
    switch{
    case p.receipt!=nil&&p.cancel==nil&&p.state=="pending"&&(q.Action=="approve"||q.Action=="deny"):
        *p.receipt=q
        p.state="answered"
        close(p.ready)
    case p.state=="pending"&&q.Action=="approve":
        if p.receipt!=nil{*p.receipt=q}
        p.state="authorized"
        p.deadline=time.Now().Add(30*time.Minute)
        p.timer=time.AfterFunc(time.Until(p.deadline),p.cancel)
        close(p.ready)
    case p.state=="pending"&&q.Action=="deny":
        p.state="denied"
        g.current=nil
        close(p.ready)
    case p.state=="authorized"&&q.Action=="revoke":
        p.cancel()
    default:w.WriteHeader(409);return
    }
    log.Printf("approval %s ref=%s",q.Action,q.Ref[:16])
    w.WriteHeader(204)
}

// ForwardLease only ever sees a public ticket. Core generates the challenge
// and verifies the phone signature before opening a session.
func(g *Gate)ForwardLease(c net.Conn,host string){
    g.forward(c,host,api.ReadScope)
}

func(g *Gate)ForwardSSH(c net.Conn,host string){
    g.forward(c,host,api.SSHScope)
}

func(g *Gate)forward(c net.Conn,host,scope string){
    defer c.Close()
    c.SetReadDeadline(time.Now().Add(4*time.Second))
    reader:=bufio.NewReaderSize(c,4097)
    line,err:=reader.ReadSlice('\n')
    if err!=nil{return}
    raw:=bytes.Clone(line[:len(line)-1])
    var t Ticket
    if json.Unmarshal(raw,&t)!=nil{return}
    canonical,_:=json.Marshal(t)
    now:=time.Now().Unix()
    if !bytes.Equal(raw,canonical)||t.Host!=host||t.HostPin!=g.pin||t.KeyID!=g.keyID||
        t.Expires<=now||t.Expires>now+120||t.Scope!=scope||len(t.Challenge)!=64{return}
    if _,err=hex.DecodeString(t.Challenge);err!=nil{return}
    c.SetReadDeadline(time.Time{})
    ctx,cancel:=context.WithCancel(context.Background())
    defer cancel()
    go func(){_,_=reader.ReadByte();cancel()}()
    var q proof
    if g.wait(ctx,cancel,raw,time.Unix(t.Expires,0),nil,&q)!=nil{return}
    c.SetWriteDeadline(time.Now().Add(2*time.Second))
    if json.NewEncoder(c).Encode(q)!=nil{return}
    <-ctx.Done()
}
