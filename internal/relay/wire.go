// Package relay carries opaque, bounded approval messages. It never dials
// destinations supplied by a client or handles any approval service secrets.
package relay

import (
    "bytes"
    "crypto/ed25519"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net/url"
    "regexp"
    "strings"
    "sync"
    "time"

    "github.com/gorilla/websocket"
)

const Limit=65536
var invalid=errors.New("invalid relay message")
var routePattern=regexp.MustCompile("^[a-f0-9]{64}$")

func ValidOrigin(s string)bool{
    u,err:=url.Parse(s)
    return err==nil&&len(s)<=320&&u.Scheme=="https"&&u.Hostname()!=""&&
        s=="https://"+u.Host+u.Path&&regexp.MustCompile("^[a-z0-9.-]+(:[0-9]{1,5})?(/[a-z0-9_-]+)*$").MatchString(u.Host+u.Path)
}

func Token()string{
    b:=make([]byte,32)
    rand.Read(b)
    return base64.RawURLEncoding.EncodeToString(b)
}

func ValidToken(s string)bool{
    b,err:=base64.RawURLEncoding.Strict().DecodeString(s)
    return err==nil&&len(b)==32&&len(s)==43
}

func Hash(s string)string{
    h:=sha256.Sum256([]byte(s))
    return hex.EncodeToString(h[:])
}

// Only flat objects on the public wire. Reject ambiguous duplicate keys.
func Decode(data []byte,v any)error{
    if len(data)>Limit{return invalid}
    d:=json.NewDecoder(bytes.NewReader(data))
    if t,err:=d.Token();err!=nil||t!=json.Delim('{'){return invalid}
    seen:=map[string]bool{}
    for d.More(){
        t,err:=d.Token()
        k,ok:=t.(string)
        if err!=nil||!ok||seen[strings.ToLower(k)]{return invalid}
        seen[strings.ToLower(k)]=true
        var value json.RawMessage
        if d.Decode(&value)!=nil{return invalid}
    }
    d=json.NewDecoder(bytes.NewReader(data))
    d.DisallowUnknownFields()
    if d.Decode(v)!=nil||d.Decode(&struct{}{})!=io.EOF{return invalid}
    return nil
}

type frame struct{
    Type string
    ID string `json:",omitempty"`
    Route string `json:",omitempty"`
    Routes []string `json:",omitempty"`
    Data []byte `json:",omitempty"`
}

type socket struct{
    *websocket.Conn
    mu sync.Mutex
}

func wrap(c *websocket.Conn)*socket{
    c.SetReadLimit(Limit)
    c.SetReadDeadline(time.Now().Add(5*time.Second))
    return &socket{Conn:c}
}

func(c *socket)send(f frame)error{
    c.mu.Lock()
    defer c.mu.Unlock()
    c.SetWriteDeadline(time.Now().Add(4*time.Second))
    return c.WriteJSON(f)
}

func(c *socket)read()(frame,error){
    var f frame
    t,b,err:=c.ReadMessage()
    if err!=nil||t!=websocket.TextMessage||Decode(b,&f)!=nil{return f,invalid}
    return f,nil
}

func(c *socket)heartbeat(done <-chan struct{}){
    touch:=func(string)error{return c.SetReadDeadline(time.Now().Add(65*time.Second))}
    touch("")
    c.SetPongHandler(touch)
    go func(){
        ticker:=time.NewTicker(20*time.Second)
        defer ticker.Stop()
        for{
            select{
            case <-done:return
            case <-ticker.C:
                if c.WriteControl(websocket.PingMessage,nil,time.Now().Add(4*time.Second))!=nil{c.Close();return}
            }
        }
    }()
}

func proof(origin,id,challenge string)[]byte{
    return []byte("janus-uplink-v2|"+origin+"|"+id+"|"+challenge)
}

func NodeID(key ed25519.PublicKey)string{return Hash(string(key))}

type Exchange struct{
    V int
    ID string
    Box []byte
}

func(e Exchange)Valid()bool{
    return e.V==2&&ValidToken(e.ID)&&len(e.Box)>81&&len(e.Box)<=45000
}
