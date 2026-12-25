// User LaunchAgent for two-host notification acceptance. This binary does not
// open database connections or grant access to any Janus managed session.
package main

import (
    "bufio"
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "crypto/tls"
    "crypto/x509"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "log"
    "net"
    "net/http"
    "net/netip"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

type macConfig struct{Host,Domain,Listen,PhoneIP string}
type restricted struct{
    net.Listener
    phone netip.Addr
}

func(l restricted)Accept()(net.Conn,error){
    for{
        c,err:=l.Listener.Accept()
        if err!=nil{return nil,err}
        peer,ok:=c.RemoteAddr().(*net.TCPAddr)
        if ok&&peer.AddrPort().Addr().Unmap()==l.phone{return c,nil}
        c.Close()
    }
}

func endpoints(cfg macConfig)(netip.AddrPort,netip.Addr,error){
    addr,_:=netip.ParseAddrPort(cfg.Listen)
    phone,_:=netip.ParseAddr(cfg.PhoneIP)
    tail:=netip.MustParsePrefix("100.64.0.0/10")
    if !tail.Contains(addr.Addr())||!tail.Contains(phone)||addr.Addr()==phone||addr.Port()==0||
        !regexp.MustCompile("^[a-z0-9.-]+[.]ts[.]net$").MatchString(cfg.Domain)||
        !regexp.MustCompile("^[A-Za-z0-9._-]{1,128}$").MatchString(cfg.Host){
        return addr,phone,errors.New("invalid Tailscale endpoints")
    }
    return addr,phone,nil
}

func macSigner(dir string)func(string)([]byte,error){
    return func(input string)([]byte,error){
        ctx,cancel:=context.WithTimeout(context.Background(),4*time.Second)
        defer cancel()
        cmd:=exec.CommandContext(ctx,filepath.Join(dir,"JanusSigner"),"sign")
        cmd.Stdin=strings.NewReader(input+"\n")
        sig,err:=cmd.Output()
        if err!=nil||len(sig)!=64{log.Print("Janus Keychain signing unavailable");return nil,errors.New("signing unavailable")}
        return sig,nil
    }
}

// A test uses the same phone signatures, lifetime and notification path as
// a database request. Even a signed approval only ends this synthetic test.
func testRequest(c net.Conn,h *approval.Hub,host string){
    defer c.Close()
    c.SetDeadline(time.Now().Add(125*time.Second))
    gate:=h.Gate()
    if gate==nil{fmt.Fprintln(c,"Not paired");return}
    ctx,cancel:=context.WithCancel(context.Background())
    defer cancel()
    go func(){var b [1]byte;_,_=c.Read(b[:]);cancel()}()
    ready:=make(chan struct{})
    go func(){
        select{
        case <-ready:fmt.Fprintln(c,"Mac test pending for up to 120 seconds")
        case <-ctx.Done():
        }
    }()
    t:=approval.Target{Host:host,Actor:"Janus notification test",Device:"Mac routing test",Address:"fixture.invalid",Database:"mac_demo",Revision:"no-database"}
    if gate.WaitReady(ctx,cancel,t,ready)==nil{
        fmt.Fprintln(c,"Signed test approval received. No database was opened.")
    }else{
        fmt.Fprintln(c,"Test closed without access. Check the service log for a signed denial.")
    }
}

func connectionRequest(c net.Conn,roster *phoneRoster,host string){
    defer c.Close()
    c.SetDeadline(time.Now().Add(3*time.Second))
    raw,err:=bufio.NewReader(io.LimitReader(c,4097)).ReadBytes('\n')
    if err!=nil{return}
    var target struct{KeyID string}
    if json.Unmarshal(raw,&target)!=nil{return}
    gate:=roster.gate(target.KeyID)
    if gate==nil{return}
    c.SetDeadline(time.Now().Add(125*time.Second))
    ctx,cancel:=context.WithCancel(context.Background())
    defer cancel()
    go func(){var b [1]byte;_,_=c.Read(b[:]);cancel()}()
    receipt,err:=gate.ConnectionProof(ctx,host,raw[:len(raw)-1])
    if err==nil{_=json.NewEncoder(c).Encode(receipt)}
}

// Fresh gateway installs have no private interface, certificate or APNs signer.
func gatewayIdentity(dir string)([]byte,error){
    path:=filepath.Join(dir,"relay-node")
    seed,err:=os.ReadFile(path)
    if os.IsNotExist(err){
        if _,e:=os.Lstat(filepath.Join(dir,"gateway.pub"));!os.IsNotExist(e){return nil,errors.New("missing gateway node key")}
        seed=make([]byte,ed25519.SeedSize)
        rand.Read(seed)
        f,e:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600)
        if e!=nil{return nil,e}
        _,err=f.Write(seed)
        if e=f.Close();err==nil{err=e}
    }
    if err!=nil||len(seed)!=ed25519.SeedSize{return nil,errors.New("invalid gateway identity")}
    pub:=ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
    publicFile:=filepath.Join(dir,"gateway.pub")
    old,e:=os.ReadFile(publicFile)
    if os.IsNotExist(e){return pub,os.WriteFile(publicFile,pub,0600)}
    if e!=nil||!pub.Equal(ed25519.PublicKey(old)){return nil,errors.New("gateway node identity changed")}
    return pub,nil
}

func serveMac(dir string)error{
    raw,err:=os.ReadFile(filepath.Join(dir,"config.json"));if err!=nil{return err}
    var cfg macConfig
    if json.Unmarshal(raw,&cfg)!=nil{return errors.New("invalid Mac configuration")}
    policy,saved,err:=api.ServicePolicy();if err!=nil{return err}
    var addr netip.AddrPort
    var phone netip.Addr
    var cert tls.Certificate
    var tcp net.Listener
    var provider *macPush
    var node []byte
    if cfg.PhoneIP=="gateway"{
        if cfg.Domain!=""||cfg.Listen!=""||!regexp.MustCompile("^[A-Za-z0-9._-]{1,128}$").MatchString(cfg.Host){return errors.New("invalid gateway installation")}
        if saved&&!policy.Gateway{return errors.New("unexpected legacy policy")}
        node,err=gatewayIdentity(dir)
        if err!=nil{return err}
        if !saved{
            status,e:=api.PublishStatus(dir,api.HostPolicy{Gateway:true},false,"","",func()bool{return true})
            if e!=nil{return e}
            defer status.Close()
            log.Print("waiting for protected gateway configuration")
            select{}
        }
    }else{
        if policy.Gateway{return errors.New("private installation cannot become a gateway node")}
        cfg.Domain,cfg.Listen=policy.PrivateConfig(cfg.Domain,cfg.Listen)
        addr,phone,err=endpoints(cfg);if err!=nil{return err}
        cert,err=tls.LoadX509KeyPair(filepath.Join(dir,"server.crt"),filepath.Join(dir,"server.key"))
        if err!=nil{return errors.New("invalid Janus TLS certificate")}
        leaf,err:=x509.ParseCertificate(cert.Certificate[0])
        if err!=nil||leaf.VerifyHostname(cfg.Domain)!=nil||!time.Now().Before(leaf.NotAfter){return errors.New("check Tailscale certificate name and expiration")}
        id,err:=os.ReadFile(filepath.Join(dir,"apns-id"));if err!=nil{return errors.New("run JanusSigner setup")}
        provider,err=newMacPush("com.janus.ai.approval.dev","9DL29GTL2M",string(id),macSigner(dir))
        if err!=nil{return err}
        if policy.Mode!=approval.RelayOnly{
            tcp,err=net.Listen("tcp4",addr.String());if err!=nil{return err}
            defer tcp.Close()
        }
    }
    socket:=func(name string)(net.Listener,error){
        path:=filepath.Join(dir,name+".sock")
        if st,err:=os.Lstat(path);err==nil{
            if st.Mode()&os.ModeSocket==0{return nil,errors.New("unexpected control path")}
            if err=os.Remove(path);err!=nil{return nil,err}
        }
        listener,err:=net.Listen("unix",path)
        if err!=nil{return nil,err}
        if err=os.Chmod(path,0600);err!=nil{listener.Close();return nil,err}
        return listener,nil
    }
    lock,err:=os.OpenFile(filepath.Join(dir,"agent.lock"),os.O_CREATE|os.O_RDWR,0600);if err!=nil{return err}
    defer lock.Close()
    if err=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{return errors.New("another Janus approval service is active")}
    var relay net.Listener
    var h *approval.Hub
    var endpoint,listen,push string
    var identity []byte
    if policy.Gateway{
        h,err=approval.NewGatewayHub(dir,cfg.Host,node)
    }else{
        relay,err=socket("push");if err!=nil{return err}
        defer relay.Close()
        endpoint=fmt.Sprintf("%s:%d",cfg.Domain,addr.Port())
        listen,push,identity=addr.String(),relay.Addr().String(),cert.Certificate[0]
        h,err=approval.NewHub(dir,cfg.Host,endpoint,push,identity,nil)
    }
    if err!=nil{return errors.New("cannot open Janus approval registry")}
    if err=h.RequirePairing(policy.PairingID,policy.PreviousEndpoint);err!=nil{return err}
    if err=h.ConfigureTransport(policy.Mode,policy.Origin,filepath.Join(dir,"relay-node"),false);err!=nil{
        if saved||policy.Mode!=approval.Dual||os.Getenv("JANUS_APPROVAL_TRANSPORT")!=""{return err}
        policy.Mode=approval.Private
        log.Print("relay unavailable; private approval remains active")
    }
    roster,err:=newRoster(phone,addr.Addr(),h,dir,cfg.Host,endpoint,push,identity,policy.PairingID,policy.PreviousEndpoint)
    if err!=nil{return errors.New("cannot open approver registry")}
    if policy.Mode==approval.RelayOnly&&len(roster.hubs)>1{return errors.New("additional private approvers require private or dual")}
    pair,err:=socket("pair");if err!=nil{return err}
    defer pair.Close()
    test,err:=socket("test");if err!=nil{return err}
    defer test.Close()
    connection,err:=socket("connect");if err!=nil{return err}
    defer connection.Close()
    ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM)
    defer cancel()
    accept:=func(l net.Listener,handle func(net.Conn)){
        for{
            c,e:=l.Accept()
            if e!=nil{cancel();return}
            handle(c)
        }
    }
    if relay!=nil{go accept(relay,provider.Serve)}
    go accept(pair,func(c net.Conn){
        api.Dispatch(dir,c,func(c net.Conn){roster.pairMode(c,policy.Mode)})
    })
    go accept(test,func(c net.Conn){api.Dispatch(dir,c,func(c net.Conn){testRequest(c,h,cfg.Host)})})
    go accept(connection,func(c net.Conn){api.Dispatch(dir,c,func(c net.Conn){connectionRequest(c,roster,cfg.Host)})})
    status,err:=api.PublishRosterStatus(dir,policy,saved,endpoint,listen,roster.needsPairing,func()bool{
        roster.mu.RLock()
        defer roster.mu.RUnlock()
        return len(roster.hubs)>1
    });if err!=nil{return err}
    defer status.Close()
    log.Printf("approval transport=%s",policy.Mode)
    if tcp==nil{<-ctx.Done();return nil}
    srv:=http.Server{Handler:roster,ReadTimeout:5*time.Second,WriteTimeout:5*time.Second,IdleTimeout:15*time.Second,MaxHeaderBytes:8192,
        TLSConfig:&tls.Config{Certificates:[]tls.Certificate{cert},MinVersion:tls.VersionTLS13}}
    go func(){<-ctx.Done();srv.Close()}()
    log.Printf("Janus macOS ready, paired=%t, native proof relay",h.Gate()!=nil)
    err=srv.ServeTLS(rosterListener{tcp,roster},"","")
    if errors.Is(err,http.ErrServerClosed){return nil}
    return err
}

func main(){
    if pluginCommand(){return}
    syscall.Umask(0077)
    home,err:=os.UserHomeDir()
    if err!=nil||os.Getuid()==0{log.Fatal("use a local user session")}
    dir:=filepath.Join(home,"Library","Application Support","JanusApproval")
    st,err:=os.Lstat(dir)
    if err!=nil||!st.IsDir()||st.Mode().Perm()&0077!=0||int(st.Sys().(*syscall.Stat_t).Uid)!=os.Getuid(){log.Fatal("requires private JanusApproval directory")}
    if len(os.Args)==2{
        switch os.Args[1]{
        case "serve":
            if err:=serveMac(dir);err!=nil{log.Fatal(err)}
            return
        case "test":
            c,err:=net.DialTimeout("unix",filepath.Join(dir,"test.sock"),2*time.Second)
            if err!=nil{log.Fatal("Mac service unavailable")}
            defer c.Close()
            c.SetDeadline(time.Now().Add(126*time.Second))
            if _,err=io.Copy(os.Stdout,c);err!=nil{log.Fatal("test disconnected")}
            return
        }
    }
    log.Fatal("usage: janus-approval serve | test")
}
