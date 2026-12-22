// Compatibility for existing Mac private/dual installations using the local Keychain signer.
package main

import (
    "bufio"
    "context"
    "crypto/tls"
    "encoding/base64"
    "fmt"
    "io"
    "log"
    "net"
    "net/http"
    "regexp"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
)

const macPayload=`{"aps":{"alert":{"title":"Janus 授权","body":"有新的访问申请，点按查看。"},"sound":"default"}}`
var routePattern=regexp.MustCompile("^[0-9a-f]{32}$")

type macPush struct{
    client *http.Client
    host,topic,team,id string
    sign func(string)([]byte,error)
    bearer string
    issued time.Time
}

// The relay handles one registration at a time and reuses the APNs connection.
func(p *macPush)authorize(now time.Time)bool{
    if p.bearer!=""&&!now.Before(p.issued)&&now.Sub(p.issued)<45*time.Minute{return true}
    encode:=base64.RawURLEncoding.EncodeToString
    header:=fmt.Sprintf(`{"alg":"ES256","kid":"%s"}`,p.id)
    claims:=fmt.Sprintf(`{"iss":"%s","iat":%d}`,p.team,now.Unix())
    msg:=encode([]byte(header))+"."+encode([]byte(claims))
    signature,err:=p.sign(msg)
    if err!=nil||len(signature)!=64{return false}
    p.bearer=msg+"."+encode(signature)
    p.issued=now
    return true
}

func(p *macPush)send(ctx context.Context,token string,expires int64,route string)bool{
    now:=time.Now()
    body,collapse:=macPayload,"janus-pending"
    if route!=""{
        if !routePattern.MatchString(route){return false}
        body=`{"janus_route":"`+route+`",`+macPayload[1:]
        collapse="janus-"+route
    }
    if !approval.ValidToken(token)||expires<=now.Unix()||expires>now.Unix()+120||!p.authorize(now){return false}
    req,err:=http.NewRequestWithContext(ctx,"POST","https://"+p.host+"/3/device/"+token,strings.NewReader(body))
    if err!=nil{return false}
    req.Header.Set("Content-Type","application/json")
    req.Header.Set("authorization","bearer "+p.bearer)
    req.Header.Set("apns-topic",p.topic)
    req.Header.Set("apns-push-type","alert")
    req.Header.Set("apns-priority","10")
    req.Header.Set("apns-expiration",strconv.FormatInt(expires,10))
    req.Header.Set("apns-collapse-id",collapse)
    resp,err:=p.client.Do(req)
    if err!=nil{log.Print("APNs transport unavailable");return false}
    defer resp.Body.Close()
    _,_=io.Copy(io.Discard,io.LimitReader(resp.Body,4096))
    if resp.StatusCode!=200{log.Printf("APNs status %d",resp.StatusCode);return false}
    return true
}

func(p *macPush)Serve(c net.Conn){
    defer c.Close()
    c.SetDeadline(time.Now().Add(7*time.Second))
    line,err:=bufio.NewReader(io.LimitReader(c,600)).ReadString('\n')
    if err!=nil{return}
    ts,token,ok:=strings.Cut(strings.TrimSuffix(line,"\n")," ")
    expires,err:=strconv.ParseInt(ts,10,64)
    if !ok||err!=nil{return}
    token,route,_:=strings.Cut(token," ")
    ctx,cancel:=context.WithTimeout(context.Background(),6*time.Second)
    defer cancel()
    go func(){var b [1]byte;_,_=c.Read(b[:]);cancel()}()
    if p.send(ctx,token,expires,route){log.Print("APNs accepted");_,_=c.Write([]byte{1})}
}

// The caller supplies one signing backend. Requests are serialized to reuse the provider token.
func newMacPush(topic,team,id string,sign func(string)([]byte,error))(*macPush,error){
    valid:=regexp.MustCompile("^[A-Z0-9]{10}$")
    if !valid.MatchString(team)||!valid.MatchString(id)||!regexp.MustCompile("^[A-Za-z0-9.-]{1,255}$").MatchString(topic)||sign==nil{
        return nil,fmt.Errorf("invalid APNs settings")
    }
    p:=&macPush{topic:topic,team:team,id:id,sign:sign,host:"api.sandbox.push.apple.com"}
    protocols:=new(http.Protocols)
    protocols.SetHTTP2(true)
    p.client=&http.Client{Timeout:6*time.Second,Transport:&http.Transport{
        Protocols:protocols,TLSClientConfig:&tls.Config{MinVersion:tls.VersionTLS12},
    },CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    return p,nil
}
