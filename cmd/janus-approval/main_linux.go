// Linux approval transport. Only Core receives the session socket and MySQL credential.
package main

import (
    "os/user"
    "crypto/tls"
    "crypto/x509"
    "encoding/base64"
    "encoding/json"
    "errors"
    "log"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "regexp"
    "strconv"
    "strings"
    "time"

    "golang.org/x/sys/unix"
    "github.com/leo1394/homebrew-janus/internal/approval"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

type config struct{
    UID uint32
    Host,Listen,Phone,PairDomain string
}

func check(err error){if err!=nil{log.Fatal("approval service configuration or startup failed")}}
func require(ok bool){if !ok{check(errors.New("invalid"))}}

func peer(c *net.UnixConn)(uint32,bool){
    fd,err:=c.SyscallConn()
    if err!=nil{return 0,false}
    ok:=false
    var uid uint32
    err=fd.Control(func(n uintptr){
        cred,e:=unix.GetsockoptUcred(int(n),unix.SOL_SOCKET,unix.SO_PEERCRED)
        if e==nil{uid,ok=cred.Uid,true}
    })
    return uid,err==nil&&ok
}

func main(){
    if pluginCommand(){return}
    require(os.Getuid()!=0&&len(os.Args)==1)
    account,err:=user.Lookup("janus-approval-core");check(err)
    core,err:=strconv.ParseUint(account.Uid,10,32);check(err)
    require(core>0&&core!=uint64(os.Getuid()))
    if info,e:=os.Lstat(api.Socket);e==nil{
        require(info.Mode()&os.ModeSocket!=0)
        check(os.Remove(api.Socket))
    }
    socket,err:=net.ListenUnix("unix",&net.UnixAddr{Name:api.Socket,Net:"unix"});check(err)
    check(os.Chmod(api.Socket,0660))
    data,err:=os.ReadFile("/etc/janus-approval/config.json");check(err)
    var cfg config
    check(json.Unmarshal(data,&cfg))
    require(cfg.UID!=0&&cfg.UID!=uint32(os.Getuid()))
    require(regexp.MustCompile("^[A-Za-z0-9._-]{1,128}$").MatchString(cfg.Host))
    policy,saved,err:=api.ServicePolicy();check(err)
    cfg.PairDomain,cfg.Listen=policy.PrivateConfig(cfg.PairDomain,cfg.Listen)
    addr,err:=net.ResolveTCPAddr("tcp",cfg.Listen);check(err)
    require(addr.Port>0)
    mode,origin:=policy.Mode,policy.Origin
    if mode!=approval.RelayOnly{
        iface,err:=net.InterfaceByName("tailscale0");check(err)
        addresses,err:=iface.Addrs();check(err)
        bound:=false
        for _,entry:=range addresses{
            ip,_,e:=net.ParseCIDR(entry.String())
            if e==nil&&ip.Equal(addr.IP){bound=true}
        }
        require(bound)
    }
    root:=os.Getenv("CREDENTIALS_DIRECTORY");require(filepath.IsAbs(root))
    cert,err:=tls.LoadX509KeyPair("/etc/janus-approval/server.crt",filepath.Join(root,"tls-key"));check(err)
    leaf,err:=x509.ParseCertificate(cert.Certificate[0]);check(err)
    domain:=strings.ToLower(cfg.PairDomain)
    if domain==""&&len(leaf.DNSNames)==1&&!strings.Contains(leaf.DNSNames[0],"*"){domain=strings.ToLower(leaf.DNSNames[0])}
    endpoint:=""
    if domain!=""{
        require(regexp.MustCompile("^[a-z0-9.-]{1,253}$").MatchString(domain))
        check(leaf.VerifyHostname(domain))
        endpoint=net.JoinHostPort(domain,strconv.Itoa(addr.Port))
    }
    phone,err:=base64.StdEncoding.DecodeString(cfg.Phone);check(err)
    dir:="/var/lib/janus-approval"
    relay:=""
    if os.Getenv("JANUS_PUSH")=="1"{relay="/run/janus-push.sock"}
    hub,err:=approval.NewHub(dir,cfg.Host,endpoint,relay,cert.Certificate[0],phone);check(err)
    check(hub.RequirePairing(policy.PairingID,policy.PreviousEndpoint))
    local:=os.Getenv("JANUS_RELAY_LOCAL")=="1"&&origin==os.Getenv("JANUS_RELAY_ORIGIN")
    if err=hub.ConfigureTransport(mode,origin,"/etc/janus-approval/relay-node",local);err!=nil{
        if saved||mode!=approval.Dual||os.Getenv("JANUS_APPROVAL_TRANSPORT")!=""{check(err)}
        policy.Mode=approval.Private
        log.Print("relay unavailable; private approval remains active")
    }
    log.Printf("approval transport=%s",policy.Mode)
    if mode!=approval.RelayOnly{
        srv:=http.Server{Addr:addr.String(),Handler:hub,ReadTimeout:5*time.Second,WriteTimeout:5*time.Second,IdleTimeout:15*time.Second,MaxHeaderBytes:8192,TLSConfig:&tls.Config{Certificates:[]tls.Certificate{cert},MinVersion:tls.VersionTLS13}}
        tcp,err:=net.Listen("tcp",addr.String());check(err)
        go func(){check(srv.ServeTLS(tcp,"",""))}()
    }
    status,err:=api.PublishStatus(dir,policy,saved,endpoint,addr.String(),hub.NeedsPairing);check(err)
    defer status.Close()
    for{
        c,err:=socket.AcceptUnix();check(err)
        uid,verified:=peer(c)
        if verified&&uid==0{api.Dispatch(dir,c,hub.PairTerminal);continue}
        gate:=hub.Gate()
        if !verified||gate==nil{c.Close();continue}
        if uint64(uid)!=core{
            a,e:=user.Lookup("janus-ssh")
            if e!=nil||uid==uint32(os.Getuid())||a.Uid!=strconv.FormatUint(uint64(uid),10){c.Close();continue}
            api.Dispatch(dir,c,func(c net.Conn){gate.ForwardSSH(c,cfg.Host)})
            continue
        }
        api.Dispatch(dir,c,func(c net.Conn){gate.ForwardLease(c,cfg.Host)})
    }
}
