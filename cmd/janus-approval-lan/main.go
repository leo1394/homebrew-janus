//go:build darwin && approvalfixture

// Disposable LAN fixture. No registry, credentials, or database connection.
package main

import (
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "crypto/tls"
    "crypto/x509"
    "crypto/x509/pkix"
    "encoding/base64"
    "fmt"
    "log"
    "math/big"
    "net"
    "net/http"
    "net/http/httptest"
    "os"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
)

func main(){
    if len(os.Args)!=2{log.Fatal("supply local LAN IP")}
    ip:=net.ParseIP(os.Args[1]).To4()
    if !ip.IsPrivate(){log.Fatal("RFC1918 address required")}
    k,err:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader);if err!=nil{log.Fatal(err)}
    now:=time.Now()
    cert:=&x509.Certificate{SerialNumber:big.NewInt(now.UnixNano()),Subject:pkix.Name{CommonName:"Janus LAN fixture"},IPAddresses:[]net.IP{ip},NotBefore:now.Add(-time.Minute),NotAfter:now.Add(15*time.Minute),KeyUsage:x509.KeyUsageDigitalSignature,ExtKeyUsage:[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
    der,err:=x509.CreateCertificate(rand.Reader,cert,cert,&k.PublicKey,k);if err!=nil{log.Fatal(err)}
    l,err:=net.Listen("tcp4",net.JoinHostPort(ip.String(),"0"));if err!=nil{log.Fatal(err)}
    fmt.Printf("--janus-lan=%s,%x\n",l.Addr(),sha256.Sum256(der))
    ctx,stop:=context.WithTimeout(context.Background(),12*time.Minute)
    defer stop()
    var mu sync.Mutex
    var gate *approval.Gate
    handler:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        mu.Lock()
        defer mu.Unlock()
        if gate==nil{
            key,e:=base64.StdEncoding.DecodeString(r.Header.Get("X-Fixture-Key"))
            if e!=nil{w.WriteHeader(400);return}
            g,e:=approval.New(key,der)
            if e!=nil{w.WriteHeader(403);return}
            gate=g
            ready:=make(chan struct{})
            go func(){
                link,end:=context.WithCancel(ctx)
                defer end()
                err:=g.WaitReady(link,end,approval.Target{Host:"LAN-demo",Actor:"Synthetic Agent",Device:"demo-only",Address:"reader@db.invalid:3306",Database:"fixture",Revision:"1"},ready)
                if err!=nil{log.Print("fixture denied or expired");return}
                log.Print("fixture authorized")
                <-link.Done()
                log.Print("fixture closed")
            }()
            select{case <-ready:case <-ctx.Done():return}
        }
        rec:=httptest.NewRecorder()
        gate.ServeHTTP(rec,r)
        log.Printf("fixture response %d",rec.Code)
        w.Header().Set("Cache-Control","no-store")
        w.Header().Set("Content-Type","application/json")
        w.WriteHeader(rec.Code)
        if rec.Code==200{_,_=w.Write(rec.Body.Bytes())}
    })
    srv:=&http.Server{Handler:handler,ReadTimeout:5*time.Second,WriteTimeout:5*time.Second,TLSConfig:&tls.Config{MinVersion:tls.VersionTLS13,Certificates:[]tls.Certificate{{Certificate:[][]byte{der},PrivateKey:k}}}}
    go func(){<-ctx.Done();srv.Close()}()
    if err:=srv.ServeTLS(l,"","");err!=http.ErrServerClosed{log.Fatal(err)}
}
