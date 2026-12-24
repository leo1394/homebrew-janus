// Linux socket-activated SSH credential service. The CLI has no access to
// the service's credential directory, SSH client, or approval channel.
package linuxssh

import (
    "context"
    "encoding/json"
    "encoding/pem"
    "fmt"
    "log"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
    "golang.org/x/sys/unix"
)

func require(ok bool){
    if !ok{log.Fatal("invalid Janus SSH service configuration or socket")}
}

func startTime(pid int)uint64{
    data,err:=os.ReadFile(fmt.Sprintf("/proc/%d/stat",pid))
    if err!=nil{return 0}
    fields:=strings.Fields(string(data[strings.LastIndexByte(string(data),')')+1:]))
    if len(fields)<20{return 0}
    value,_:=strconv.ParseUint(fields[19],10,64)
    return value
}

func peer(c *net.UnixConn)cm.Peer{
    fd,err:=c.SyscallConn()
    if err!=nil{return cm.Peer{}}
    var p cm.Peer
    err=fd.Control(func(n uintptr){
        cred,e:=unix.GetsockoptUcred(int(n),unix.SOL_SOCKET,unix.SO_PEERCRED)
        if e==nil{p.UID,p.PID=cred.Uid,int(cred.Pid)}
    })
    if err!=nil||p.PID<=0{return cm.Peer{}}
    p.Start=startTime(p.PID)
    return p
}

func desktop(ctx context.Context,p cm.Peer,d cm.Device)error{
    if p.Start==0||startTime(p.PID)!=p.Start{return os.ErrPermission}
    prompt,cancel:=context.WithTimeout(ctx,2*time.Minute);defer cancel()
    subject:=fmt.Sprintf("%d,%d,%d",p.PID,p.Start,p.UID)
    cmd:=exec.CommandContext(prompt,"/usr/bin/pkcheck","--action-id",d.Action(),"--process",subject,"--allow-user-interaction")
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    if cmd.Run()!=nil||startTime(p.PID)!=p.Start{return os.ErrPermission}
    return nil
}

func Serve(){
    require(os.Getuid()!=0&&len(os.Args)==2&&os.Getenv("LISTEN_PID")==strconv.Itoa(os.Getpid())&&os.Getenv("LISTEN_FDS")=="1")
    file:=os.NewFile(3,"janus-ssh")
    listener,err:=net.FileListener(file);require(err==nil);file.Close()
    socket,ok:=listener.(*net.UnixListener);require(ok)
    root:=os.Getenv("CREDENTIALS_DIRECTORY");require(filepath.IsAbs(root))
    read:=func(id string)[]byte{
        b,e:=os.ReadFile(filepath.Join(root,id));require(e==nil)
        return b
    }
    var reg registry
    require(json.Unmarshal(read("devices"),&reg)==nil)
    m:=cm.Manager{Host:reg.Host,Devices:reg.Devices}
    require(len(m.Devices)==0||m.Validate()==nil)
    m.Local=desktop
    m.Secret=func(id string)([]byte,error){
        return os.ReadFile(filepath.Join(root,"ssh-"+id))
    }
    for _,d:=range m.Devices{
        require(d.UID!=uint32(os.Getuid()))
        if d.Mode!="local"&&m.Remote==nil{
            block,_:=pem.Decode(read("server.crt"));require(block!=nil&&block.Type=="CERTIFICATE")
            gate,e:=api.NewVerifier(read("trusted-phone"),block.Bytes);require(e==nil)
            m.Remote=gate.WaitSSH
        }
    }
    slots:=make(chan struct{},8)
    for{
        c,e:=socket.AcceptUnix();require(e==nil)
        p:=peer(c)
        allowed:=false
        for _,d:=range m.Devices{if p.UID==d.UID{allowed=true;break}}
        if !allowed{
            c.SetDeadline(time.Now().Add(time.Second))
            if p.UID==0&&p.PID>0{c.Write([]byte("ready\n"))}else{c.Write([]byte("unknown\n"))}
            c.CloseWrite()
            c.Close()
            continue
        }
        select{case slots<-struct{}{}:default:c.Close();continue}
        go func(){
            defer func(){<-slots}()
            file,err:=os.Open(directory+"/sessions")
            if err!=nil{c.Close();return}
            defer file.Close()
            if unix.Flock(int(file.Fd()),unix.LOCK_SH|unix.LOCK_NB)!=nil{c.Close();return}
            m.Serve(context.Background(),c,p)
        }()
    }
}
