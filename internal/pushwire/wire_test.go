package pushwire

import (
    "bufio"
    "context"
    "encoding/base64"
    "encoding/json"
    "io"
    "net"
    "os"
    "strings"
    "testing"
    "time"
)

func previewFixture()string{return base64.StdEncoding.EncodeToString(make([]byte,796))}

func TestPayload(t *testing.T){
    box,route:=previewFixture(),strings.Repeat("a",32)
    if !ValidPreview(box){t.Fatal("valid envelope rejected")}
    if body,id:=Payload("",box);body!=Generic||id!="janus-pending"{t.Fatal("unrouted notification must stay generic")}
    for _,bad:=range []string{route+"0",route[:31],strings.ToUpper(route),route[:31]+"g",route+"\n"}{
        if body,id:=Payload(bad,box);body!=""||id!=""{t.Fatal("invalid route accepted")}
    }
    plain,id:=Payload(route,"")
    if plain!=`{"janus_route":"`+route+`",`+Generic[1:]||id!="janus-"+route{t.Fatal("legacy payload changed")}
    for _,bad:=range []string{"",box[1:],box+"A",box[:1061]+"B==","!"+box[1:],base64.StdEncoding.EncodeToString(make([]byte,797))}{
        if ValidPreview(bad){t.Fatal("malformed preview accepted")}
        if body,key:=Payload(route,bad);body!=plain||key!=id{t.Fatal("unsafe fallback")}
    }
    body,key:=Payload(route,box)
    var msg struct{
        Route string `json:"janus_route"`
        Preview string `json:"janus_preview"`
        APS struct{
            Mutable int `json:"mutable-content"`
            Alert struct{Title,Body string}
            Sound string
        }
    }
    if len(body)>4096||json.Unmarshal([]byte(body),&msg)!=nil||msg.Route!=route||msg.Preview!=box||key!=id||
        msg.APS.Mutable!=1||msg.APS.Sound!="default"||msg.APS.Alert.Title!="Janus Approval"||msg.APS.Alert.Body!="New access request. Tap to review."{t.Fatal("invalid APNs envelope")}
}

func TestReadBounds(t *testing.T){
    for _,line:=range []string{"","123 token","bad token route\n","123\n","123 "+strings.Repeat("a",2044)+"\n","preview-v1\n"}{
        a,b:=net.Pipe()
        a.SetDeadline(time.Now().Add(2*time.Second))
        go func(){
            defer b.Close()
            io.WriteString(b,line)
            if line=="preview-v1\n"{io.ReadFull(b,make([]byte,1))}
        }()
        _,_,_,_,ok:=Read(a)
        a.Close()
        if ok{t.Fatal("accepted incomplete or oversized request")}
    }
}

func TestPushSocket(t *testing.T){
    for _,mode:=range []string{"preview","legacy-close","legacy-nack","generic","invalid","no-route","lost-ack","reject","cancel"}{
        t.Run(mode,func(t *testing.T){
            dir,err:=os.MkdirTemp("/tmp","pushwire-")
            if err!=nil{t.Fatal(err)}
            defer os.RemoveAll(dir)
            path:=dir+"/push.sock"
            l,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"})
            if err!=nil{t.Fatal(err)}
            defer l.Close()
            deadline:=time.Now().Add(3*time.Second)
            l.SetDeadline(deadline)
            accept:=func()net.Conn{
                c,e:=l.Accept()
                if e!=nil{t.Fatal(e)}
                c.SetDeadline(deadline)
                return c
            }
            ctx,cancel:=context.WithDeadline(t.Context(),deadline)
            defer cancel()
            route,box:=strings.Repeat("c",32),previewFixture()
            switch mode{
            case "generic":box=""
            case "invalid":box="invalid"
            case "no-route":route=""
            }
            done:=make(chan bool,1)
            go func(){done<-Send(ctx,path,"test-token",route,123,box)}()
            expected:=box
            if mode=="legacy-close"||mode=="legacy-nack"{
                c:=accept()
                line,e:=bufio.NewReader(c).ReadString('\n')
                if mode=="legacy-nack"{c.Write([]byte{0})}
                c.Close()
                if e!=nil||line!="preview-v1\n"{t.Fatal("token sent before protocol negotiation")}
                expected=""
            }
            if mode=="invalid"||mode=="no-route"{expected=""}
            c:=accept()
            defer c.Close()
            expires,token,r,preview,ok:=Read(c)
            if !ok||expires!=123||token!="test-token"||r!=route||preview!=expected{t.Fatal("unexpected delivery")}
            success:=false
            switch mode{
            case "lost-ack":c.Close()
            case "reject":c.Write([]byte{0})
            case "cancel":cancel()
            default:success=true;c.Write([]byte{1})
            }
            select{
            case got:=<-done:if got!=success{t.Fatal("wrong acknowledgement result")}
            case <-time.After(time.Second):t.Fatal("did not stop after delivery")
            }
            l.SetDeadline(time.Now().Add(20*time.Millisecond))
            if extra,e:=l.Accept();e==nil{extra.Close();t.Fatal("duplicate submission")}else if ne,ok:=e.(net.Error);!ok||!ne.Timeout(){t.Fatal(e)}
        })
    }
}

func TestSendUnavailable(t *testing.T){
    if Send(t.Context(),t.TempDir()+"/missing","token","",123,""){t.Fatal("missing service confirmed")}
}

func TestReadLegacyAndFailedNegotiation(t *testing.T){
    for _,probe:=range []bool{false,true}{
        a,b:=net.Pipe()
        a.SetDeadline(time.Now().Add(2*time.Second))
        go func(){
            defer b.Close()
            if probe{
                io.WriteString(b,"preview-v1\n")
                return
            }
            io.WriteString(b,"123 token\n")
        }()
        expires,token,route,preview,ok:=Read(a)
        a.Close()
        if probe{
            if ok{t.Fatal("accepted disconnected negotiation")}
        }else if !ok||expires!=123||token!="token"||route!=""||preview!=""{t.Fatal("invalid legacy token-only frame")}
    }
}
