//go:build darwin || linux

package approvalplugin

import (
    "crypto/ed25519"
    "crypto/hmac"
    "crypto/rand"
    "crypto/sha1"
    "encoding/base32"
    "encoding/binary"
    "encoding/json"
    "errors"
    "fmt"
    "net"
    "net/http"
    "net/http/httptest"
    "net/http/httputil"
    "net/url"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/gorilla/websocket"
    approval "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/leo1394/homebrew-janus/internal/relay"
)

func TestEnrollmentErrors(t *testing.T){
    dir:=t.TempDir()
    var origin string
    calls:=0
    srv:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.URL.Path=="/v3/node/challenge"{
            _=json.NewEncoder(w).Encode(approval.NodeChallenge{Origin:origin,Challenge:relay.Token()})
            return
        }
        calls++
        w.WriteHeader(403)
    }))
    defer srv.Close()
    p:=approval.HostPolicy{Mode:approval.RelayOnly,Origin:srv.URL}
    signer:=func(q approval.NodeChallenge)(approval.NodeProof,error){return q.Sign(filepath.Join(dir,"node"),true)}
    prompt:=func(string)([]byte,error){t.Fatal("prompt for wrong origin");return nil,nil}
    if enrollNode(srv.Client(),p,signer,prompt)!=errAdmission{t.Fatal("origin mismatch")}
    origin=srv.URL
    for _,input:=range []string{"","12345","12345a","000000"}{
        err:=enrollNode(srv.Client(),p,signer,func(string)([]byte,error){
            if input==""{return nil,errEntry}
            return []byte(input),nil
        })
        if err==nil||input!=""&&strings.Contains(err.Error(),input){t.Fatal("invalid MFA accepted or exposed")}
    }
    if calls!=1{t.Fatal("invalid input reached Relay")}
}

// JANUS_TEST_RELAY points at a locally built janus-app-notifications binary.
// All requests stay on loopback. A fresh, ephemeral authenticator is used.
func TestRelayAdmissionIntegration(t *testing.T){
    binaryPath:=os.Getenv("JANUS_TEST_RELAY")
    if binaryPath==""{t.Skip("set JANUS_TEST_RELAY to exercise the actual broker")}
    dir:=t.TempDir()
    if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
    secret:=make([]byte,20)
    rand.Read(secret)
    file:=filepath.Join(dir,"totp")
    if err:=os.WriteFile(file,[]byte(base32.StdEncoding.EncodeToString(secret)),0600);err!=nil{t.Fatal(err)}
    l,err:=net.Listen("tcp","127.0.0.1:0")
    if err!=nil{t.Fatal(err)}
    addr:=l.Addr().String()
    l.Close()
    target,_:=url.Parse("http://"+addr)
    proxy:=httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(target))
    defer proxy.Close()
    start:=func()func(){
        cmd:=exec.Command(binaryPath,"-listen",addr,"-origin",proxy.URL,"-nodes",os.DevNull)
        cmd.Env=[]string{"JANUS_RELAY_TOTP_FILE="+file,"JANUS_RELAY_ADMISSION_DIR="+dir}
        if err:=cmd.Start();err!=nil{t.Fatal(err)}
        stop:=func(){_=cmd.Process.Kill();_=cmd.Wait()}
        for end:=time.Now().Add(5*time.Second);time.Now().Before(end);{
            conn,e:=net.DialTimeout("tcp",addr,time.Second)
            if e==nil{conn.Close();return stop}
            time.Sleep(25*time.Millisecond)
        }
        stop()
        t.Fatal("broker startup failed")
        return nil
    }
    stop:=start()
    defer func(){stop()}()
    path:=filepath.Join(dir,"relay-node")
    p:=approval.HostPolicy{Mode:approval.RelayOnly,Origin:proxy.URL}
    signer:=func(q approval.NodeChallenge)(approval.NodeProof,error){return q.Sign(path,true)}
    code:=func(string)([]byte,error){
        h:=hmac.New(sha1.New,secret)
        h.Write(binary.BigEndian.AppendUint64(nil,uint64(time.Now().Unix()/30)))
        sum:=h.Sum(nil)
        v:=binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff
        return fmt.Appendf(nil,"%06d",v%1000000),nil
    }
    if err=enrollNode(proxy.Client(),p,signer,code);err!=nil{t.Fatal(err)}
    stop()
    stop=func(){}
    stop=start()
    seed,err:=os.ReadFile(path)
    if err!=nil{t.Fatal(err)}
    key:=ed25519.NewKeyFromSeed(seed)
    id:=relay.NodeID(key.Public().(ed25519.PublicKey))
    dialer:=websocket.Dialer{TLSClientConfig:proxy.Client().Transport.(*http.Transport).TLSClientConfig}
    c,_,err:=dialer.Dial("wss"+proxy.URL[5:]+"/v2/uplink",nil)
    if err!=nil{t.Fatal(err)}
    defer c.Close()
    c.SetReadDeadline(time.Now().Add(3*time.Second))
    var frame struct{Type,ID string}
    if c.ReadJSON(&frame)!=nil||frame.Type!="challenge"{t.Fatal("uplink challenge")}
    sig:=ed25519.Sign(key,[]byte("janus-uplink-v2|"+proxy.URL+"|"+id+"|"+frame.ID))
    if c.WriteJSON(map[string]any{"Type":"authenticate","ID":id,"Data":sig})!=nil{t.Fatal("auth")}
    token:=relay.Token()
    if c.WriteJSON(map[string]any{"Type":"routes","Routes":[]string{relay.Hash(token)}})!=nil{t.Fatal("route")}
    done:=make(chan error,1)
    go func(){
        for end:=time.Now().Add(2*time.Second);time.Now().Before(end);{
            body,_:=json.Marshal(relay.Exchange{V:2,ID:relay.Token(),Box:make([]byte,128)})
            req,_:=http.NewRequest("POST",proxy.URL+"/v2/exchange",strings.NewReader(string(body)))
            req.Header.Set("Authorization","Bearer "+token)
            req.Header.Set("Content-Type","application/json")
            res,e:=proxy.Client().Do(req)
            if e!=nil{done<-e;return}
            res.Body.Close()
            if res.StatusCode==200{done<-nil;return}
            if res.StatusCode!=503{break}
            time.Sleep(10*time.Millisecond)
        }
        done<-errors.New("exchange failed")
    }()
    if c.ReadJSON(&frame)!=nil||frame.Type!="request"{t.Fatal("no request after restart")}
    if c.WriteJSON(map[string]any{"Type":"reply","ID":frame.ID,"Data":[]byte("ok")})!=nil{t.Fatal("reply")}
    if err=<-done;err!=nil{t.Fatal(err)}
}

func TestRelayMFATerminal(t *testing.T){
    if os.Getenv("JANUS_TEST_MFA_TTY")!="fixture"{t.Skip("requires an isolated foreground test pty")}
    code,err:=readRelayCode("https://relay.example")
    if err!=nil||string(code)!="012345"{t.Fatal("terminal entry failed",err)}
    if _,err=readRelayCode("https://relay.example");err!=errEntry{t.Fatal("terminal cancellation failed")}
}
