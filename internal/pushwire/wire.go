// Package pushwire carries fixed alerts and optional opaque, authenticated previews.
package pushwire

import (
    "bufio"
    "context"
    "encoding/base64"
    "fmt"
    "io"
    "net"
    "regexp"
    "strconv"
    "strings"
    "time"
)

const Generic=`{"aps":{"alert":{"title":"Janus Approval","body":"New access request. Tap to review."},"sound":"default"}}`
var routePattern=regexp.MustCompile("^[0-9a-f]{32}$")

func ValidPreview(value string)bool{
    if len(value)!=1064{return false}
    box,err:=base64.StdEncoding.Strict().DecodeString(value)
    return err==nil&&len(box)==796&&base64.StdEncoding.EncodeToString(box)==value
}

func Payload(route,preview string)(string,string){
    if route==""{return Generic,"janus-pending"}
    if !routePattern.MatchString(route){return "",""}
    prefix:=`{"janus_route":"`+route+`",`
    body:=Generic[1:]
    if ValidPreview(preview){
        prefix+=`"janus_preview":"`+preview+`",`
        body=strings.Replace(body,`"aps":{`,`"aps":{"mutable-content":1,`,1)
    }
    return prefix+body,"janus-"+route
}

// Probe before transmitting any token. A legacy listener closes on the
// non-numeric preamble, so only this step is safe to retry on a new socket.
func Send(ctx context.Context,path,token,route string,expires int64,preview string)bool{
    d:=net.Dialer{Timeout:time.Second}
    c,err:=d.DialContext(ctx,"unix",path)
    if err!=nil{return false}
    defer c.Close()
    stop:=context.AfterFunc(ctx,func(){c.Close()});defer stop()
    c.SetDeadline(time.Now().Add(6*time.Second))
    var ack [1]byte
    extra:=""
    if route!=""&&ValidPreview(preview){
        if _,err=io.WriteString(c,"preview-v1\n");err!=nil{return false}
        if _,err=io.ReadFull(c,ack[:]);err!=nil||ack[0]!=2{
            c.Close()
            return Send(ctx,path,token,route,expires,"")
        }
        extra=" "+preview
    }
    if _,err=fmt.Fprintf(c,"%d %s %s%s\n",expires,token,route,extra);err!=nil{return false}
    _,err=io.ReadFull(c,ack[:])
    return err==nil&&ack[0]==1
}

func Read(c net.Conn)(int64,string,string,string,bool){
    r:=bufio.NewReader(io.LimitReader(c,2048))
    line,err:=r.ReadString('\n')
    if err!=nil{return 0,"","","",false}
    extended:=line=="preview-v1\n"
    if extended{
        if _,err=c.Write([]byte{2});err!=nil{return 0,"","","",false}
        line,err=r.ReadString('\n')
        if err!=nil{return 0,"","","",false}
    }
    ts,rest,ok:=strings.Cut(strings.TrimSuffix(line,"\n")," ")
    expires,err:=strconv.ParseInt(ts,10,64)
    token,route,_:=strings.Cut(rest," ")
    var preview string
    if extended{route,preview,_=strings.Cut(route," ")}
    return expires,token,route,preview,ok&&err==nil
}
