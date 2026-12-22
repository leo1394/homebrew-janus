// Linux systemd socket-activated service. No agent-controlled arguments.
package main

import (
    "context"
    "bytes"
    "encoding/pem"
    "encoding/base64"
    "encoding/json"
    "errors"
    "log"
    "net"
    "os"
    "path/filepath"
    "regexp"
    "strconv"
    "time"

    "golang.org/x/sys/unix"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/leo1394/homebrew-janus/internal/sessionserve"
    "github.com/leo1394/homebrew-janus/internal/store"
)

type config struct{
    UID uint32
    Host,Listen,Phone,User,Server,Database,Revision,PairDomain string
    Port int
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
    require(os.Getuid()!=0&&os.Getenv("LISTEN_PID")==strconv.Itoa(os.Getpid())&&os.Getenv("LISTEN_FDS")=="1")
    file:=os.NewFile(3,"approval")
    listener,err:=net.FileListener(file);check(err);file.Close()
    socket,ok:=listener.(*net.UnixListener);require(ok)
    data,err:=os.ReadFile("/etc/janus-approval/config.json");check(err)
    var cfg config
    check(json.Unmarshal(data,&cfg))
    require(cfg.UID!=0&&cfg.UID!=uint32(os.Getuid()))
    for _,v:=range []string{cfg.Host,cfg.User,cfg.Server,cfg.Database,cfg.Revision}{
        require(regexp.MustCompile("^[A-Za-z0-9._-]{1,128}$").MatchString(v))
    }
    require(regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,63}$").MatchString(cfg.Database))
    root:=os.Getenv("CREDENTIALS_DIRECTORY");require(filepath.IsAbs(root))
    phone,err:=os.ReadFile(filepath.Join(root,"trusted-phone"));check(err)
    if cfg.Phone!=""{
        expected,err:=base64.StdEncoding.Strict().DecodeString(cfg.Phone);check(err)
        require(bytes.Equal(expected,phone))
    }
    raw,err:=os.ReadFile("/etc/janus-approval/server.crt");check(err)
    block,_:=pem.Decode(raw);require(block!=nil&&block.Type=="CERTIFICATE")
    gate,err:=api.NewVerifier(phone,block.Bytes);check(err)
    s:=store.Store{Root:"/var/lib/janus-approval-core"}
    p,a,fresh,err:=s.PrepareDatabase("mysql",cfg.User,cfg.Server,cfg.Port,cfg.Database,"","verify");check(err)
    if fresh{p,err=s.RegisterDatabase(p,a);check(err)}
    require(p.DatabaseTLS==""&&p.DatabaseTLSPin==""&&p.DatabaseCA=="")
    log.Printf("remote read device %s",p.ID)
    slots:=make(chan struct{},8)
    for{
        c,err:=socket.AcceptUnix();check(err)
        uid,verified:=peer(c)
        if !verified||uid!=cfg.UID{c.Close();continue}
        select{case slots<-struct{}{}:default:c.Close();continue}
        go func(c net.Conn){
            defer func(){<-slots}()
            c.SetDeadline(time.Now().Add(33*time.Minute))
            _=sessionserve.ServeRemote(context.Background(),s,c,gate,p,cfg.Host,"uid="+strconv.Itoa(int(cfg.UID)),cfg.Revision,func()([]byte,error){
                return os.ReadFile(filepath.Join(root,"mysql"))
            })
        }(c)
    }
}
