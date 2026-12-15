package database

import (
    "bytes"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/tls"
    "crypto/x509"
    "crypto/x509/pkix"
    "encoding/pem"
    "errors"
    "fmt"
    "io"
    "math/big"
    "net"
    "strings"
    "testing"
    "time"
)

func testCertificate(t *testing.T,from,to time.Time,names ...string)tls.Certificate{
    t.Helper()
    key,err:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader);if err!=nil{t.Fatal(err)}
    template:=&x509.Certificate{SerialNumber:big.NewInt(1),Subject:pkix.Name{CommonName:"private-subject"},NotBefore:from,NotAfter:to}
    for _,name:=range names{if ip:=net.ParseIP(name);ip!=nil{template.IPAddresses=append(template.IPAddresses,ip)}else{template.DNSNames=append(template.DNSNames,name)}}
    der,err:=x509.CreateCertificate(rand.Reader,template,template,&key.PublicKey,key);if err!=nil{t.Fatal(err)}
    leaf,err:=x509.ParseCertificate(der);if err!=nil{t.Fatal(err)}
    return tls.Certificate{Certificate:[][]byte{der},PrivateKey:key,Leaf:leaf}
}

func roundtripCertificate(t *testing.T,target Target,err error)CertificateChecks{
    t.Helper()
    var wire bytes.Buffer
    if err:=WriteStartupFailure(&wire,err);err!=nil{t.Fatal(err)}
    for _,unsafe:=range []string{"private","CERTIFICATE",target.Host,"--tls disabled"}{
        if strings.Contains(wire.String(),unsafe){t.Fatal("sensitive detail in startup record")}
    }
    var failure *StartupError
    if !errors.As(parseStartupFailure(wire.String(),target,true),&failure)||failure.Diagnostic.Code!="tls_certificate"||failure.Diagnostic.Certificate==nil{
        t.Fatal("missing certificate diagnosis")
    }
    return *failure.Diagnostic.Certificate
}

func TestCertificateVerificationPlatformError(t *testing.T){
    now:=time.Now()
    for _,tc:=range []struct{name,host string;from,to time.Duration;validity,hostCheck,trust CertificateCheck}{
        {"trusted wrong IP","192.0.2.1",-time.Hour,time.Hour,CheckPassed,CheckFailed,CheckPassed},
        {"expired","db.example",-2*time.Hour,-time.Hour,CheckExpired,CheckPassed,CheckFailed},
        {"future","db.example",time.Hour,2*time.Hour,CheckNotYetValid,CheckPassed,CheckFailed},
    }{
        t.Run(tc.name,func(t *testing.T){
            cert:=testCertificate(t,now.Add(tc.from),now.Add(tc.to),"db.example")
            ca:=pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:cert.Leaf.Raw})
            target:=Target{Host:tc.host,Port:3307,User:"private-user",CAPEM:string(ca)}
            e:=fmt.Errorf("wrapped: %w",&tls.CertificateVerificationError{UnverifiedCertificates:[]*x509.Certificate{cert.Leaf},Err:errors.New("private platform verifier text")})
            checks:=roundtripCertificate(t,target,connectionError(target,e))
            if checks.Validity!=tc.validity||checks.Host!=tc.hostCheck||checks.Trust!=tc.trust{t.Fatalf("unexpected certificate status %+v",checks)}
        })
    }
}

func TestMySQLCertificateFailureBeforeAuthentication(t *testing.T){
    now:=time.Now()
    cert:=testCertificate(t,now.Add(-time.Hour),now.Add(time.Hour))
    listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer listener.Close()
    done:=make(chan error,1)
    go func(){
        conn,err:=listener.Accept();if err!=nil{done<-err;return};defer conn.Close()
        conn.SetDeadline(time.Now().Add(4*time.Second))
        if _,err=conn.Write(mysqlGreeting(1|512|2048|32768|524288));err!=nil{done<-err;return}
        var request [36]byte
        if _,err=io.ReadFull(conn,request[:]);err!=nil{done<-err;return}
        if request[0]!=32||request[5]&8==0{done<-errors.New("expected SSLRequest");return}
        server:=tls.Server(conn,&tls.Config{Certificates:[]tls.Certificate{cert},MinVersion:tls.VersionTLS13})
        if server.Handshake()==nil{done<-errors.New("accepted untrusted peer");return}
        done<-nil
    }()
    target:=Target{Host:"127.0.0.1",Port:listener.Addr().(*net.TCPAddr).Port,User:"private-user"}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    db,err:=Open(ctx,target,[]byte("private-password"))
    if err==nil{db.Close();t.Fatal("accepted invalid certificate")}
    if e:=<-done;e!=nil{t.Fatal(e)}
    checks:=roundtripCertificate(t,target,err)
    if checks.Validity!=CheckPassed||checks.Host!=CheckFailed||!checks.NoHostNames||(checks.Trust!=CheckUntrusted&&checks.Trust!=CheckFailed){t.Fatalf("incomplete diagnosis %+v",checks)}
}
