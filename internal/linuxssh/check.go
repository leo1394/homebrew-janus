package linuxssh

import (
    "bytes"
    "context"
    "errors"
    "net"
    "strconv"
    "time"

    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
    "golang.org/x/crypto/ssh"
)

// Registration uses a separate Janus worker without access to saved credentials.
// Discovery stops at host key exchange. Verification opens no remote session.
func check(ctx context.Context,e cm.Endpoint,pin string,candidate []byte)(string,error){
    address:=net.JoinHostPort(e.Host,strconv.Itoa(e.Port))
    dialer:=net.Dialer{Timeout:12*time.Second}
    raw,err:=dialer.DialContext(ctx,"tcp",address)
    if err!=nil{return "",errors.New("SSH target unreachable")}
    defer raw.Close()
    raw.SetDeadline(time.Now().Add(20*time.Second))
    fingerprint:=""
    used:=false
    failed:=errors.New("SSH verification failed; check the host key and login")
    cfg:=ssh.ClientConfig{User:e.User,HostKeyCallback:func(_ string,_ net.Addr,k ssh.PublicKey)error{
        fingerprint=ssh.FingerprintSHA256(k)
        if pin!=fingerprint{return failed}
        return nil
    }}
    if pin!=""{
        if len(candidate)==0||bytes.IndexByte(candidate,0)>=0{return "",failed}
        cfg.Auth=[]ssh.AuthMethod{ssh.PasswordCallback(func()(string,error){
            if fingerprint!=pin{return "",failed}
            used=true
            return string(candidate),nil
        })}
    }
    conn,_,_,err:=ssh.NewClientConn(raw,address,&cfg)
    if err==nil{conn.Close()}
    if pin==""&&fingerprint!=""{return fingerprint,nil}
    if err!=nil||!used{return "",failed}
    return fingerprint,nil
}
