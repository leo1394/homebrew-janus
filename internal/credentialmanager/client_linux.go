package credentialmanager

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "os/signal"
    "time"

    "golang.org/x/sys/unix"
    "golang.org/x/term"
)

// Attach never accepts a socket path from the caller. The socket is owned by
// systemd in /run, outside the caller's writable directories.
func Attach(ctx context.Context,e Endpoint,local bool,in *os.File,out,status io.Writer,register func()error)error{
    fd:=int(in.Fd())
    w,h,err:=term.GetSize(fd)
    if err!=nil||!validSize(w,h){return errors.New("Janus SSH requires an interactive terminal")}
    d:=net.Dialer{Timeout:3*time.Second}
    c,err:=d.DialContext(ctx,"unix",Socket)
    if err!=nil{return errors.New("Janus SSH is unavailable; run janus spawn to initialize or repair it")}
    defer c.Close()
    stop:=context.AfterFunc(ctx,func(){c.Close()});defer stop()
    c.SetDeadline(time.Now().Add(5*time.Second))
    enc:=json.NewEncoder(c)
    if err=enc.Encode(Request{e,local,w,h,false});err!=nil{return err}
    reader:=bufio.NewReader(c)
    mode,err:=reader.ReadString('\n')
    if err!=nil{return denied}
    switch mode{
    case "unknown\n":return errors.New("SSH registration required; run janus spawn USER@HOST [-p PORT]")
    case "remote\n","local\n","both\n","either\n":
    default:return denied
    }
    if mode=="either\n"{if local{mode="local\n"}else{mode="remote\n"}}
    if mode=="local\n"||mode=="both\n"{fmt.Fprintln(status,"Waiting for desktop authorization…")}
    if mode=="remote\n"||mode=="both\n"{fmt.Fprintln(status,"Waiting for phone approval…")}
    c.SetDeadline(time.Now().Add(5*time.Minute))
    line,err:=reader.ReadString('\n')
    if line=="failed\n"{return errors.New("Janus SSH connection failed; check host key, credentials and PTY access")}
    if err!=nil||line!="ok\n"{return denied}
    c.SetDeadline(time.Time{})
    if register!=nil{if err=register();err!=nil{return err}}
    original,err:=term.MakeRaw(fd);if err!=nil{return err}
    defer term.Restore(fd,original)
    resize:=make(chan os.Signal,1)
    signal.Notify(resize,unix.SIGWINCH);defer signal.Stop(resize)
    done:=make(chan error,1)
    go func(){_,e:=io.Copy(out,reader);done<-e}()
    poll:=[]unix.PollFd{{Fd:int32(fd),Events:unix.POLLIN}}
    buf:=make([]byte,4096)
    for{
        select{
        case err:=<-done:return err
        case <-resize:
            if w,h,e:=term.GetSize(fd);e==nil&&validSize(w,h){
                if err=enc.Encode(frame{Width:w,Height:h});err!=nil{return err}
            }
        default:
        }
        n,err:=unix.Poll(poll,100)
        if err==unix.EINTR{continue}
        if err!=nil{return err}
        if n==0{continue}
        n,err=in.Read(buf)
        if err!=nil{return err}
        if err=enc.Encode(frame{Data:buf[:n]});err!=nil{return err}
    }
}

// Inspect returns only the calling account's policy. It never starts an approval.
func Inspect(ctx context.Context,e Endpoint)(string,error){
    d:=net.Dialer{Timeout:3*time.Second}
    c,err:=d.DialContext(ctx,"unix",Socket)
    if err!=nil{
        if errors.Is(err,os.ErrNotExist)||errors.Is(err,unix.ECONNREFUSED){return "",nil}
        return "",err
    }
    defer c.Close()
    c.SetDeadline(time.Now().Add(6*time.Second))
    writeErr:=json.NewEncoder(c).Encode(Request{Endpoint:e,Width:80,Height:24,Inspect:true})
    line,err:=bufio.NewReader(c).ReadString('\n')
    if line=="unknown\n"{return "",nil}
    if err!=nil||writeErr!=nil{return "",errors.New("Janus could not check SSH registration")}
    switch line{
    case "local\n","remote\n","either\n","both\n":return line[:len(line)-1],nil
    }
    return "",denied
}

// Only an administrator can verify that the newly activated broker is running.
func Ready(ctx context.Context)error{
    d:=net.Dialer{Timeout:5*time.Second}
    c,err:=d.DialContext(ctx,"unix",Socket)
    if err!=nil{return err}
    defer c.Close()
    c.SetDeadline(time.Now().Add(5*time.Second))
    reply,err:=bufio.NewReader(c).ReadString('\n')
    if err!=nil||reply!="ready\n"{return errors.New("Janus SSH failed to start; previous settings retained")}
    return nil
}
