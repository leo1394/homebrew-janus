//go:build darwin || linux

package approvalplugin

import (
    "bytes"
    "crypto/ed25519"
    "crypto/tls"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "time"

    approval "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "golang.org/x/sys/unix"
    "golang.org/x/term"
)

var errAdmission=errors.New("Relay admission unavailable; check the HTTPS origin and Builder TOTP setup")
var errProof=errors.New("cannot initialize Relay node; check the approval plugin version and node identity permissions")
var errEntry=errors.New("Relay MFA cancelled, timed out or invalid; enter six digits in a private foreground terminal")
var errThrottle=errors.New("Relay admission rate limited; wait five minutes before retrying")

func(h transportHost)proof(q approval.NodeChallenge)(approval.NodeProof,error){
    var proof approval.NodeProof
    c,err:=net.DialTimeout("unix",filepath.Join(h.dir,"transport.sock"),time.Second)
    if err!=nil{return proof,errProof}
    defer c.Close()
    c.SetDeadline(time.Now().Add(2*time.Second))
    d:=json.NewDecoder(io.LimitReader(c,6144))
    var s approval.HostStatus
    if d.Decode(&s)!=nil||!s.Valid()||s.Policy.Gateway!=q.Gateway||json.NewEncoder(c).Encode(q)!=nil||d.Decode(&proof)!=nil{
        return proof,errProof
    }
    return proof,nil
}

func readRelayCode(origin string)([]byte,error){
    f,err:=os.OpenFile("/dev/tty",os.O_RDWR,0)
    if err!=nil{return nil,errEntry}
    defer f.Close()
    fd:=int(f.Fd())
    foreground,err:=unix.IoctlGetInt(fd,unix.TIOCGPGRP)
    if err!=nil||foreground!=unix.Getpgrp(){return nil,errEntry}
    if _,err=fmt.Fprintf(f,"Authorize this node at %s (all phone approvals on this host)\nRelay MFA (6 digits, Enter to submit): ",origin);err!=nil{return nil,errEntry}
    state,err:=term.MakeRaw(fd)
    if err!=nil{return nil,errEntry}
    defer func(){_=term.Restore(fd,state);fmt.Fprintln(f)}()
    deadline:=time.Now().Add(100*time.Second)
    code:=make([]byte,6)
    defer clear(code)
    var b [1]byte
    for i:=0;;{
        remaining:=time.Until(deadline)
        if remaining<=0||fd>=unix.FD_SETSIZE{return nil,errEntry}
        var readers unix.FdSet
        readers.Set(fd)
        timeout:=unix.NsecToTimeval(remaining.Nanoseconds())
        n,e:=unix.Select(fd+1,&readers,nil,nil,&timeout)
        if e==unix.EINTR{continue}
        if e!=nil||n!=1||!readers.IsSet(fd){return nil,errEntry}
        if _,e=io.ReadFull(f,b[:]);e!=nil{return nil,errEntry}
        switch b[0]{
        case 8,127:
            if i>0{i--}
        case 10,13:
            if i!=6{return nil,errEntry}
            return bytes.Clone(code),nil
        default:
            if b[0]<'0'||b[0]>'9'||i==6{return nil,errEntry}
            code[i]=b[0]
            i++
        }
    }
}

func(h transportHost)admit(p approval.HostPolicy)error{
    client:=&http.Client{Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse},
        Transport:&http.Transport{TLSClientConfig:&tls.Config{MinVersion:tls.VersionTLS13}}}
    defer client.CloseIdleConnections()
    return enrollNode(client,p,h.proof,readRelayCode)
}

func enrollNode(client *http.Client,p approval.HostPolicy,sign func(approval.NodeChallenge)(approval.NodeProof,error),prompt func(string)([]byte,error))error{
    res,err:=client.Post(p.Origin+"/v3/node/challenge","application/json",nil)
    if err!=nil{return errAdmission}
    defer res.Body.Close()
    if res.StatusCode==429{return errThrottle}
    var q approval.NodeChallenge
    if res.StatusCode!=200||json.NewDecoder(io.LimitReader(res.Body,1024)).Decode(&q)!=nil||q.Origin!=p.Origin||len(q.Challenge)!=43{return errAdmission}
    q.Gateway=p.Gateway
    proof,err:=sign(q)
    if err!=nil||len(proof.Node)!=32||!ed25519.Verify(proof.Node,q.Message(proof.Node),proof.Signature){return errProof}
    digits,err:=prompt(p.Origin)
    if err!=nil{return err}
    defer clear(digits)
    if len(digits)!=6{return errEntry}
    for _,c:=range digits{if c<'0'||c>'9'{return errEntry}}
    data,err:=json.Marshal(struct{
        approval.NodeProof
        Challenge string
        Gateway bool
        Code string
    }{proof,q.Challenge,q.Gateway,string(digits)})
    if err!=nil{return errEntry}
    defer clear(data)
    reply,err:=client.Post(p.Origin+"/v3/node/admit","application/json",bytes.NewReader(data))
    if err!=nil{return errAdmission}
    defer reply.Body.Close()
    switch reply.StatusCode{
    case 204:return nil
    case 403:return errors.New("Relay MFA rejected or expired; check the authenticator and retry with a fresh code")
    case 409:return errors.New("Relay registration mode conflict; check Builder Gateway support")
    case 429:return errThrottle
    default:return errAdmission
    }
}
