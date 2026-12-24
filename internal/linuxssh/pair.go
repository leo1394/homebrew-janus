package linuxssh

import (
    "bufio"
    "context"
    "crypto/tls"
    "errors"
    "fmt"
    "io"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/skip2/go-qrcode"
)

type identity struct{
    Domain string
    Certificate,Key []byte
}

// First pairing is performed by an isolated one-shot Janus worker. The phone
// trust anchor never comes from the long-running notification plugin.
func enroll(listener net.Listener,host,domain string,cert tls.Certificate,display func(string)error)([]byte,error){
    var result []byte
    der:=cert.Certificate[0]
    endpoint:=net.JoinHostPort(domain,fmt.Sprint(listener.Addr().(*net.TCPAddr).Port))
    dir,err:=os.MkdirTemp("","janus-pair-");if err!=nil{return result,err};defer os.RemoveAll(dir)
    hub,err:=approval.NewHub(dir,host,endpoint,"",der,nil);if err!=nil{return result,err}
    srv:=http.Server{Handler:hub,ReadTimeout:5*time.Second,WriteTimeout:5*time.Second,IdleTimeout:10*time.Second,MaxHeaderBytes:8192,
        TLSConfig:&tls.Config{MinVersion:tls.VersionTLS13,Certificates:[]tls.Certificate{cert}}}
    defer srv.Close()
    go srv.ServeTLS(listener,"","")
    c,other:=net.Pipe();defer c.Close()
    go hub.PairTerminal(other)
    c.SetDeadline(time.Now().Add(181*time.Second))
    if _,err=io.WriteString(c,"PAIR\n");err!=nil{return result,err}
    in:=bufio.NewReader(c)
    invitation,err:=in.ReadString('\n')
    invitation=strings.TrimSpace(invitation)
    if err!=nil||!api.ValidPairInvite("PAIR",[]byte(invitation)){return result,errors.New("cannot start phone pairing")}
    if err=display(invitation);err!=nil{return result,err}
    line,err:=in.ReadString('\n')
    if err!=nil||line!="paired\n"{return result,errors.New("phone pairing expired")}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    if err=srv.Shutdown(ctx);err!=nil{return result,err}
    result,err=os.ReadFile(filepath.Join(dir,"paired-phone"));if err!=nil{return result,err}
    if _,err=api.NewVerifier(result,der);err!=nil{return result,err}
    return result,nil
}

func displayInvite(value string)error{
    code,err:=qrcode.New(value,qrcode.Low);if err!=nil{return err}
    fmt.Fprintln(os.Stderr,"Open Janus Approval on your phone and scan privately within 3 minutes.")
    fmt.Fprint(os.Stderr,"\x1b[97;40m",code.ToSmallString(false),"\x1b[0m")
    return nil
}
