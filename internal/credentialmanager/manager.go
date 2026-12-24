// Package credentialmanager authorizes a specific operation, never a password export.
package credentialmanager

import (
    "bufio"
    "context"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "regexp"
    "strconv"
    "strings"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

const Socket="/run/janus-ssh.sock"

type Endpoint struct{
    User,Host string
    Port int
}

func(e Endpoint)Address()string{return e.User+"@"+net.JoinHostPort(e.Host,strconv.Itoa(e.Port))}

type Device struct{
    Endpoint
    ID,Revision,Fingerprint,Mode string
    UID uint32
}

type Peer struct{
    UID uint32
    PID int
    Start uint64
}

type Manager struct{
    Host string
    Devices []Device
    Remote func(context.Context,context.CancelFunc,api.Target)error
    Local func(context.Context,Peer,Device)error
    Secret func(string)([]byte,error)
}

var label=regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$")
var identifier=regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")
var denied=errors.New("SSH authorization unavailable or denied")

func ValidEndpoint(e Endpoint)bool{
    return label.MatchString(e.User)&&label.MatchString(e.Host)&&e.Host==strings.ToLower(e.Host)&&e.Port>=1&&e.Port<=65535
}

func(m *Manager)Validate()error{
    if !label.MatchString(m.Host)||len(m.Devices)==0{return denied}
    ids:=map[string]bool{}
    targets:=map[Endpoint]bool{}
    for _,d:=range m.Devices{
        pin,err:=base64.RawStdEncoding.Strict().DecodeString(strings.TrimPrefix(d.Fingerprint,"SHA256:"))
        if !identifier.MatchString(d.ID)||ids[d.ID]||targets[d.Endpoint]||d.UID==0||
            !label.MatchString(d.Revision)||!ValidEndpoint(d.Endpoint)||
            !strings.HasPrefix(d.Fingerprint,"SHA256:")||err!=nil||len(pin)!=32{return denied}
        switch d.Mode{
        case "local","remote","both","either":
        default:return denied
        }
        ids[d.ID],targets[d.Endpoint]=true,true
    }
    return nil
}

type Request struct{
    Endpoint
    Local bool
    Width,Height int
    Inspect bool
}

func(m *Manager)authorize(ctx context.Context,cancel context.CancelFunc,p Peer,d Device,local bool)error{
    if p.UID!=d.UID||p.UID==0||ctx.Err()!=nil{return denied}
    switch d.Mode{
    case "remote","local","both":
        if local{return denied}
    case "either":
    default:return denied
    }
    if d.Mode=="local"||d.Mode=="both"||local{
        if m.Local==nil||m.Local(ctx,p,d)!=nil{return denied}
        if d.Mode!="both"{return ctx.Err()}
    }
    if m.Remote==nil||ctx.Err()!=nil{return denied}
    t:=api.Target{Host:m.Host,Actor:fmt.Sprintf("uid=%d pid=%d",p.UID,p.PID),Device:d.ID,Address:d.Address(),Revision:d.Revision}
    if m.Remote(ctx,cancel,t)!=nil{return denied}
    return ctx.Err()
}

// Exactly one request and one PTY per socket. Input before approval is invalid.
// Closing either the client or the approval transport tears down the SSH connection.
func(m *Manager)Serve(parent context.Context,c net.Conn,p Peer){
    defer c.Close()
    ctx,cancel:=context.WithTimeout(parent,30*time.Minute)
    defer cancel()
    stop:=context.AfterFunc(ctx,func(){c.Close()});defer stop()
    c.SetDeadline(time.Now().Add(5*time.Second))
    scanner:=bufio.NewScanner(c)
    var r Request
    if !scanner.Scan()||len(scanner.Bytes())>2048||json.Unmarshal(scanner.Bytes(),&r)!=nil||!validSize(r.Width,r.Height){return}
    var device Device
    for _,d:=range m.Devices{
        if d.Endpoint==r.Endpoint&&d.UID==p.UID{device=d;break}
    }
    if device.ID==""{io.WriteString(c,"unknown\n");return}
    c.SetDeadline(time.Time{})
    ready:=make(chan struct{})
    input:=make(chan frame,8)
    go func(){
        defer cancel()
        for scanner.Scan(){
            select{case <-ready:default:return}
            var f frame
            if json.Unmarshal(scanner.Bytes(),&f)!=nil{return}
            select{
            case input<-f:
            case <-ctx.Done():return
            case <-time.After(10*time.Second):return
            }
        }
    }()
    if _,err:=io.WriteString(c,device.Mode+"\n");err!=nil{return}
    if r.Inspect{return}
    if m.authorize(ctx,cancel,p,device,r.Local)!=nil{io.WriteString(c,"denied\n");return}
    if err:=m.terminal(ctx,c,device,r,input,ready);err!=nil{
        select{case <-ready:default:io.WriteString(c,"failed\n")}
    }
}
