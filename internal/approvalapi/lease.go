// Package approvalapi defines the local boundary between trusted Core and the
// optional phone transport. No credential or session stream crosses it.
package approvalapi

import (
    "bufio"
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "strconv"
    "time"
)

const Protocol = 1
const Socket = "/run/janus-approval/dispatch.sock"
const SSHScope = "允许完整 SSH 交互终端访问"
const ReadScope = "MySQL read only · sql.query + sql.inspect · single database · idle 15 min · max 30 min"

type Target struct {
    Host string
    Actor string
    Device string
    Address string
    Database string
    Revision string
}

type Ticket struct {
    Target
    HostPin string
    KeyID string
    Challenge string
    Expires int64
    Scope string
}

type Proof struct{Action,Ref,Signature string; Time int64}

type Authorizer interface{
    Wait(context.Context,context.CancelFunc,Target)error
}

func hash(data []byte)string{
    sum:=sha256.Sum256(data)
    return hex.EncodeToString(sum[:])
}

// The phone trust anchor is provisioned independently of the service socket.
type Verifier struct{
    public *ecdsa.PublicKey
    pin,id string
    dial func(context.Context)(net.Conn,error)
}

func NewVerifier(phone,cert []byte)(*Verifier,error){
    x,y:=elliptic.Unmarshal(elliptic.P256(),phone)
    if x==nil||len(cert)==0{return nil,errors.New("invalid trusted approval identity")}
    return &Verifier{&ecdsa.PublicKey{Curve:elliptic.P256(),X:x,Y:y},hash(cert),hash(phone),func(ctx context.Context)(net.Conn,error){
        d:=net.Dialer{Timeout:2*time.Second}
        return d.DialContext(ctx,"unix",Socket)
    }},nil
}

func(v *Verifier)approved(raw []byte,q Proof,now,expiry int64)bool{
    if q.Action!="approve"||now>=expiry||q.Time<now-30||q.Time>now+30||q.Time>=expiry||q.Ref!=hash(raw){return false}
    sig,err:=base64.StdEncoding.Strict().DecodeString(q.Signature)
    sum:=sha256.Sum256([]byte("janus-approval-v1|"+v.pin+"|approve|"+q.Ref+"|"+strconv.FormatInt(q.Time,10)))
    return err==nil&&ecdsa.VerifyASN1(v.public,sum[:],sig)
}

// A new nonce belongs to this live connection. The plugin must keep its end
// open until revocation. EOF, shutdown or an unexpected byte cancels the lease.
func(v *Verifier)Wait(ctx context.Context,cancel context.CancelFunc,t Target)error{
    return v.wait(ctx,cancel,t,ReadScope)
}

func(v *Verifier)WaitSSH(ctx context.Context,cancel context.CancelFunc,t Target)error{
    return v.wait(ctx,cancel,t,SSHScope)
}

func(v *Verifier)wait(ctx context.Context,cancel context.CancelFunc,t Target,scope string)error{
    denied:=errors.New("approval_denied")
    c,err:=v.dial(ctx)
    if err!=nil{return denied}
    stop:=context.AfterFunc(ctx,func(){c.Close()})
    accepted:=false
    defer func(){if !accepted{stop();c.Close()}}()
    var nonce [32]byte
    rand.Read(nonce[:])
    expires:=time.Now().Unix()+120
    raw,err:=json.Marshal(Ticket{t,v.pin,v.id,hex.EncodeToString(nonce[:]),expires,scope})
    if err!=nil||len(raw)>4096{return denied}
    c.SetDeadline(time.Unix(expires,0))
    if _,err=c.Write(append(raw,'\n'));err!=nil{return denied}
    var q Proof
    reader:=bufio.NewReaderSize(c,2048)
    line,err:=reader.ReadSlice('\n')
    if err!=nil||reader.Buffered()!=0{return denied}
    dec:=json.NewDecoder(bytes.NewReader(line))
    dec.DisallowUnknownFields()
    if dec.Decode(&q)!=nil||dec.Decode(new(any))!=io.EOF||!v.approved(raw,q,time.Now().Unix(),expires)||ctx.Err()!=nil{return denied}
    accepted=true
    c.SetDeadline(time.Now().Add(30*time.Minute))
    go func(){
        defer c.Close()
        defer cancel()
        var b [1]byte
        _,_=c.Read(b[:])
    }()
    return nil
}
