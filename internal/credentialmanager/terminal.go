package credentialmanager

import (
    "bytes"
    "context"
    "io"
    "net"
    "strconv"
    "time"

    "golang.org/x/crypto/ssh"
)

type frame struct{
    Data []byte `json:",omitempty"`
    Width,Height int `json:",omitempty"`
}

func validSize(w,h int)bool{return w>0&&h>0&&w<=4096&&h<=4096}

func(m *Manager)terminal(ctx context.Context,c net.Conn,d Device,r Request,input <-chan frame,ready chan struct{})error{
    address:=net.JoinHostPort(d.Host,strconv.Itoa(d.Port))
    dialer:=net.Dialer{Timeout:15*time.Second}
    raw,err:=dialer.DialContext(ctx,"tcp",address)
    if err!=nil{return err}
    defer raw.Close()
    stop:=context.AfterFunc(ctx,func(){raw.Close()});defer stop()
    raw.SetDeadline(time.Now().Add(20*time.Second))
    // Go SSH verifies the server key before calling PasswordCallback.
    config:=&ssh.ClientConfig{User:d.User,HostKeyCallback:func(_ string,_ net.Addr,k ssh.PublicKey)error{
        if ssh.FingerprintSHA256(k)!=d.Fingerprint{return denied}
        return ctx.Err()
    },Auth:[]ssh.AuthMethod{ssh.PasswordCallback(func()(string,error){
        if ctx.Err()!=nil||m.Secret==nil{return "",denied}
        b,err:=m.Secret(d.ID);defer clear(b)
        if err!=nil||len(b)==0||bytes.IndexByte(b,0)>=0||ctx.Err()!=nil{return "",denied}
        return string(b),nil
    })}}
    conn,ch,req,err:=ssh.NewClientConn(raw,address,config)
    if err!=nil{return err}
    client:=ssh.NewClient(conn,ch,req)
    defer client.Close()
    session,err:=client.NewSession()
    if err!=nil{return err}
    stdin,err:=session.StdinPipe();if err!=nil{return err}
    if err=session.RequestPty("xterm-256color",r.Height,r.Width,ssh.TerminalModes{});err!=nil{return err}
    // Do not let shell output impersonate a protocol status.
    started:=make(chan struct{})
    out:=&terminalWriter{ctx,c,started}
    session.Stdout,session.Stderr=out,out
    if err=session.Shell();err!=nil{return err}
    raw.SetDeadline(time.Time{})
    close(ready)
    if _,err=io.WriteString(c,"ok\n");err!=nil{return err}
    close(started)
    go func(){
        defer raw.Close()
        for{
            select{
            case <-ctx.Done():return
            case f:=<-input:
                if len(f.Data)>0{
                    if _,e:=stdin.Write(f.Data);e!=nil{return}
                }else if !validSize(f.Width,f.Height)||session.WindowChange(f.Height,f.Width)!=nil{return}
            }
        }
    }()
    return session.Wait()
}

type terminalWriter struct{
    ctx context.Context
    stream io.Writer
    ready <-chan struct{}
}

func(w *terminalWriter)Write(b []byte)(int,error){
    select{case <-w.ready:return w.stream.Write(b);case <-w.ctx.Done():return 0,w.ctx.Err()}
}
