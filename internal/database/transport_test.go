package database

import (
    "context"
    "crypto/tls"
    "encoding/pem"
    "errors"
    "io"
    "net"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Simulate just the greeting, SSLRequest, authentication result and COM_PING.
// Discard the authentication response without decoding or recording it.
func serveTestLogin(conn net.Conn,cert *tls.Certificate,reject bool)bool{
    defer conn.Close()
    conn.SetDeadline(time.Now().Add(3*time.Second))
    caps:=uint32(1|512|32768|524288)
    if cert!=nil{caps|=2048}
    if _,err:=conn.Write(mysqlGreeting(caps));err!=nil{return false}
    sequence:=byte(2)
    if cert!=nil{
        var request [36]byte
        if _,err:=io.ReadFull(conn,request[:]);err!=nil||request[0]!=32||request[5]&8==0{return false}
        server:=tls.Server(conn,&tls.Config{Certificates:[]tls.Certificate{*cert},MinVersion:tls.VersionTLS12})
        if server.Handshake()!=nil{return false}
        conn=server;sequence++
    }
    var header [4]byte
    if _,err:=io.ReadFull(conn,header[:]);err!=nil{return false}
    size:=int64(header[0])|int64(header[1])<<8|int64(header[2])<<16
    if _,err:=io.CopyN(io.Discard,conn,size);err!=nil{return false}
    if reject{
        conn.Write([]byte{9,0,0,sequence,255,21,4,'#','2','8','0','0','0'})
        return true
    }
    ok:=[]byte{7,0,0,sequence,0,0,0,2,0,0,0}
    conn.Write(ok)
    var ping [5]byte
    if _,err:=io.ReadFull(conn,ping[:]);err==nil&&ping[4]==14{ok[3]=1;conn.Write(ok)}
    return true
}

func TestInteractiveMySQLTransport(t *testing.T){
    now:=time.Now()
    makeCert:=func()*tls.Certificate{c:=testCertificate(t,now.Add(-time.Hour),now.Add(time.Hour));return &c}
    a,b:=makeCert(),makeCert()
    expired:=testCertificate(t,now.Add(-2*time.Hour),now.Add(-time.Hour))
    trusted:=testCertificate(t,now.Add(-time.Hour),now.Add(time.Hour),"127.0.0.1")
    trustedCA:=string(pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:trusted.Leaf.Raw}))
    pin,changed:=certificateFingerprint(a.Leaf),certificateFingerprint(b.Leaf)
    ca:=string(pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:a.Leaf.Raw}))
    for _,tc:=range []struct{
        name string
        first,second *tls.Certificate
        mode,pin,ca string
        choice trustDecision
        reject bool
        prompts,logins int
        success bool
        savedMode,savedPin string
    }{
        {"verified with CA",&trusted,&trusted,"verify","",trustedCA,"",false,0,1,true,"verify",""},
        {"changed again during rotation",a,&trusted,"auto",changed,"",trustRemember,false,1,0,false,"auto",changed},
        {"remember certificate",a,a,"auto","","",trustRemember,false,1,1,true,"auto",pin},
        {"trust once",a,a,"auto","","",trustOnce,false,1,1,true,"auto",""},
        {"decline",a,a,"auto","","","",false,1,0,false,"auto",""},
        {"invalid reply",a,a,"auto","","","unexpected",false,1,0,false,"auto",""},
        {"approved certificate changed before retry",a,b,"auto","","",trustRemember,false,1,0,false,"auto",""},
        {"remembered fingerprint",a,a,"auto",pin,"","",false,0,1,true,"auto",pin},
        {"changed fingerprint",b,b,"auto",pin,"",trustRemember,false,1,1,true,"auto",changed},
        {"reject changed certificate",b,b,"auto",pin,"","",false,1,0,false,"auto",pin},
        {"no downgrade for pinned device",nil,nil,"auto",pin,"",trustRemember,false,0,0,false,"auto",pin},
        {"strict verify",a,a,"verify","","",trustRemember,false,0,0,false,"verify",""},
        {"explicit CA",a,a,"auto","",ca,trustRemember,false,0,0,false,"auto",""},
        {"expired certificate",&expired,a,"auto","","",trustRemember,false,0,0,false,"auto",""},
        {"authentication failed",a,a,"auto","","",trustRemember,true,1,1,false,"auto",""},
        {"credentials rejected on saved pin",a,a,"auto",pin,"",trustRemember,true,0,1,false,"auto",pin},
        {"plaintext denied",nil,nil,"auto","","","",false,1,0,false,"auto",""},
        {"plaintext once",nil,nil,"auto","","",trustOnce,false,1,1,true,"auto",""},
        {"plaintext remembered",nil,nil,"auto","","",trustRemember,false,1,1,true,"disabled",""},
        {"explicit plaintext",nil,nil,"disabled","","","",false,0,1,true,"disabled",""},
    }{
        t.Run(tc.name,func(t *testing.T){
            listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer listener.Close()
            results:=make(chan int,1)
            go func(){
                logins:=0
                for _,cert:=range []*tls.Certificate{tc.first,tc.second}{
                    conn,err:=listener.Accept();if err!=nil{break}
                    if serveTestLogin(conn,cert,tc.reject){logins++}
                }
                results<-logins
            }()
            p:=janus.Profile{Host:"127.0.0.1",User:"fixture",Port:listener.Addr().(*net.TCPAddr).Port,DatabaseTLS:tc.mode,DatabaseTLSPin:tc.pin,DatabaseCA:tc.ca}
            prompts:=0
            ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
            db,saved,err:=openInteractive(ctx,p,[]byte("synthetic"),func(_ context.Context,target Target,fp string)trustDecision{
                prompts++
                expected:="";if tc.first!=nil{expected=certificateFingerprint(tc.first.Leaf)}
                if target!=ProfileTarget(p)||fp!=expected{t.Fatal("incorrect approval binding")}
                return tc.choice
            })
            if db!=nil{db.Close()};listener.Close()
            if (err==nil)!=tc.success||prompts!=tc.prompts||saved.DatabaseTLS!=tc.savedMode||saved.DatabaseTLSPin!=tc.savedPin{
                t.Fatalf("error=%v prompts=%d mode=%q pin saved=%v",err,prompts,saved.DatabaseTLS,saved.DatabaseTLSPin!="")
            }
            if n:=<-results;n!=tc.logins{t.Fatalf("authentication packets: %d",n)}
        })
    }
}

func TestInteractiveConnectionRefusedDoesNotPrompt(t *testing.T){
    l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)}
    port:=l.Addr().(*net.TCPAddr).Port;l.Close()
    db,_,err:=openInteractive(context.Background(),janus.Profile{Host:"127.0.0.1",User:"fixture",Port:port,DatabaseTLS:"auto"},nil,func(context.Context,Target,string)trustDecision{t.Fatal("prompted on network error");return ""})
    var failure *ConnectionError
    if db!=nil||!errors.As(err,&failure)||failure.Code!="connection_failed"{t.Fatal(err)}
}

func TestMySQLPinnedOwnerRechecksNewSessions(t *testing.T){
    now:=time.Now()
    first:=testCertificate(t,now.Add(-time.Hour),now.Add(time.Hour))
    changed:=testCertificate(t,now.Add(-time.Hour),now.Add(time.Hour))
    listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer listener.Close()
    auth:=make(chan bool,2)
    go func(){
        for _,cert:=range []*tls.Certificate{&first,&changed}{
            conn,err:=listener.Accept();if err!=nil{return}
            auth<-serveTestLogin(conn,cert,false)
        }
    }()
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    target:=Target{Host:"127.0.0.1",Port:listener.Addr().(*net.TCPAddr).Port,User:"fixture",TLSMode:"auto",TLSPin:certificateFingerprint(first.Leaf)}
    db,err:=Open(ctx,target,[]byte("synthetic"));if err!=nil{t.Fatal(err)}
    s:=NewSessions(db,"fixture");defer s.Shutdown()
    if _,err=s.Open(ctx);err==nil||s.Accepting(){t.Fatal("stale owner still accepts new sessions")}
    if !<-auth||<-auth{t.Fatal("credential sent after certificate changed")}
}
