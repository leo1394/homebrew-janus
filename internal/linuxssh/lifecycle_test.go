package linuxssh

import (
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/ed25519"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "crypto/tls"
    "crypto/x509"
    "net/http/httptest"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"
    "time"

    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
    "golang.org/x/crypto/ssh"
)

func TestDeviceLifecycle(t *testing.T){
    r:=registry{Host:"builder"}
    d:=cm.Device{ID:"test",UID:1001,Mode:"remote",Revision:"1",Fingerprint:"SHA256:"+strings.Repeat("A",43),Endpoint:cm.Endpoint{Host:"example.test",User:"tester",Port:22}}
    if r.update("add",d)!=nil||r.update("add",d)==nil{t.Fatal("registration")}
    _,unit,policy,err:=r.settings()
    if err!=nil||!strings.Contains(unit,"trusted-phone")||strings.Contains(policy,"<action"){t.Fatal("server approval")}
    other:=d;other.UID++
    for _,op:=range []string{"remove","rotate","policy"}{
        if r.update(op,other)==nil{t.Fatal("cross-account access",op)}
    }
    if r.update("rotate",d)!=nil||r.Devices[0].Revision!="2"||r.Devices[0].Fingerprint!=d.Fingerprint{t.Fatal("rotation lost identity")}
    d.Mode="local"
    if r.update("policy",d)!=nil{t.Fatal("desktop change")}
    _,unit,policy,err=r.settings()
    if err!=nil||strings.Contains(unit,"trusted-phone")||!strings.Contains(policy,r.Devices[0].Action()){t.Fatal("desktop authorization")}
    if r.update("remove",d)!=nil{t.Fatal("remove")}
    _,unit,policy,err=r.settings()
    if err!=nil||strings.Contains(unit,"Credential")||strings.Contains(policy,"<action"){t.Fatal("stale access after last deletion")}
}

func TestActivationRollback(t *testing.T){
    root:=t.TempDir()
    first,second:=filepath.Join(root,"encrypted"),filepath.Join(root,"policy")
    if err:=os.WriteFile(first,[]byte("previous"),0600);err!=nil{t.Fatal(err)}
    failed:=errors.New("activation failed")
    recovered:=false
    err:=apply([]change{{first,[]byte("candidate"),0600},{second,[]byte("policy"),0644}},func()error{return failed},func()error{
        b,e:=os.ReadFile(first)
        recovered=e==nil&&string(b)=="previous"
        return nil
    })
    if _,e:=os.Stat(second);!errors.Is(err,failed)||!recovered||!os.IsNotExist(e){t.Fatal("partial activation")}
    if err=os.Symlink(first,second);err!=nil{t.Fatal(err)}
    if apply([]change{{second,[]byte("changed"),0644}},func()error{return nil},nil)==nil{t.Fatal("symlink accepted")}
}

func TestVerifyCandidateBeforeSaving(t *testing.T){
    l,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer l.Close()
    _,key,_:=ed25519.GenerateKey(rand.Reader)
    signer,_:=ssh.NewSignerFromKey(key)
    var attempts atomic.Int32
    cfg:=&ssh.ServerConfig{PasswordCallback:func(_ ssh.ConnMetadata,p []byte)(*ssh.Permissions,error){
        attempts.Add(1)
        if string(p)=="fixture"{return nil,nil}
        return nil,os.ErrPermission
    }}
    cfg.AddHostKey(signer)
    go func(){
        for{
            c,e:=l.Accept();if e!=nil{return}
            c.SetDeadline(time.Now().Add(3*time.Second))
            conn,_,_,e:=ssh.NewServerConn(c,cfg)
            if e==nil{conn.Close()}
            c.Close()
        }
    }()
    endpoint:=cm.Endpoint{Host:"127.0.0.1",Port:l.Addr().(*net.TCPAddr).Port,User:"fixture"}
    ctx:=context.Background()
    pin,err:=check(ctx,endpoint,"",nil)
    if err!=nil||pin!=ssh.FingerprintSHA256(signer.PublicKey()){t.Fatal("fingerprint")}
    if _,e:=check(ctx,endpoint,"wrong",[]byte("fixture"));e==nil||attempts.Load()!=0{t.Fatal("password sent before pin validation")}
    if _,e:=check(ctx,endpoint,pin,[]byte("wrong"));e==nil{t.Fatal("accepted invalid credential")}
    if _,e:=check(ctx,endpoint,pin,[]byte("fixture"));e!=nil||attempts.Load()!=2{t.Fatal("failed credential validation",e)}
}

func TestFirstPhonePairing(t *testing.T){
    l,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer l.Close()
    key,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    pub,_:=key.PublicKey.Bytes()
    fixture:=httptest.NewTLSServer(http.NotFoundHandler())
    defer fixture.Close()
    roots:=x509.NewCertPool()
    roots.AddCert(fixture.Certificate())
    id,err:=enroll(l,"builder","127.0.0.1",fixture.TLS.Certificates[0],func(invite string)error{
        phone:=base64.StdEncoding.EncodeToString(pub)
        digest:=sha256.Sum256([]byte("janus-pair-v1|"+invite+"|"+phone+"|"))
        sig,_:=ecdsa.SignASN1(rand.Reader,key,digest[:])
        raw,_:=json.Marshal(map[string]string{"Invite":invite,"Phone":phone,"Signature":base64.StdEncoding.EncodeToString(sig)})
        // This test emulates the phone's out-of-band certificate pin.
        tc:=&tls.Config{RootCAs:roots,VerifyConnection:func(s tls.ConnectionState)error{
            if strings.Split(invite,"/")[4]!=fmt.Sprintf("%x",sha256.Sum256(s.PeerCertificates[0].Raw)){return os.ErrPermission}
            return nil
        }}
        client:=http.Client{Timeout:5*time.Second,Transport:&http.Transport{TLSClientConfig:tc}}
        resp,e:=client.Post("https://"+l.Addr().String()+"/v1/pair","application/json",bytes.NewReader(raw))
        if e!=nil{return e}
        defer resp.Body.Close()
        if resp.StatusCode!=200{return errors.New("pairing rejected")}
        return nil
    })
    if err!=nil||!bytes.Equal(pub,id){t.Fatal("phone not bound",err)}
}
