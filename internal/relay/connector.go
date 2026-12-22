package relay

import (
    "crypto/ed25519"
    "crypto/tls"
    "log"
    "math/rand/v2"
    "time"

    "github.com/gorilla/websocket"
)

// An embedded connector can only deliver ciphertext to the local host.
// Loopback is for a broker on the very same machine.
type Connector struct{
    Origin string
    Local bool
    Enrolling func()bool
    Key ed25519.PrivateKey
    Routes func()[]string
    Changed <-chan struct{}
    Handle func(route,id string,box []byte)[]byte
}

func(x *Connector)Run(){
    slots:=make(chan struct{},4)
    delay:=time.Second
    for{
        then:=time.Now()
        x.connect(slots)
        if time.Since(then)>time.Minute{delay=time.Second}
        if delay==time.Second{log.Print("relay uplink disconnected")}
        pause:=delay+rand.N(delay/2)
        if x.Enrolling!=nil{
            if x.Enrolling(){pause=time.Second}
            select{case <-time.After(pause):case <-x.Changed:}
        }else{time.Sleep(pause)}
        delay=min(delay*2,40*time.Second)
    }
}

func(x *Connector)connect(slots chan struct{}){
    target:="wss"+x.Origin[5:]+"/v2/uplink"
    if x.Local{target="ws://127.0.0.1:8787/v2/uplink"}
    d:=websocket.Dialer{HandshakeTimeout:5*time.Second,TLSClientConfig:&tls.Config{MinVersion:tls.VersionTLS13}}
    conn,resp,err:=d.Dial(target,nil)
    if resp!=nil{defer resp.Body.Close()}
    if err!=nil{return}
    c:=wrap(conn)
    defer c.Close()
    challenge,err:=c.read()
    if err!=nil||challenge.Type!="challenge"||!ValidToken(challenge.ID){return}
    id:=NodeID(x.Key.Public().(ed25519.PublicKey))
    if c.send(frame{Type:"authenticate",ID:id,Data:ed25519.Sign(x.Key,proof(x.Origin,id,challenge.ID))})!=nil{return}
    done:=make(chan struct{})
    defer close(done)
    c.heartbeat(done)
    go func(){
        for{
            if c.send(frame{Type:"routes",Routes:x.Routes()})!=nil{c.Close();return}
            select{case <-done:return;case <-x.Changed:}
        }
    }()
    for{
        f,err:=c.read()
        if err!=nil||f.Type!="request"||!ValidToken(f.ID)||!routePattern.MatchString(f.Route)||len(f.Data)<=43{return}
        select{
        case slots<-struct{}{}:
            go func(){
                defer func(){<-slots}()
                data:=x.Handle(f.Route,string(f.Data[:43]),f.Data[43:])
                if c.send(frame{Type:"reply",ID:f.ID,Data:data})!=nil{c.Close()}
            }()
        default:return
        }
    }
}
