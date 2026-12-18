//go:build darwin && !janus_no_plugins

package plugin

import (
    "context"
    "crypto/tls"
    "errors"
    "fmt"
    "io"
    "net"
    "net/http"
    "net/url"
    "strings"
    "syscall"
    "time"
)

var redirectDenied=errors.New("release redirect rejected")

func checkRedirect(req *http.Request,via []*http.Request)error{
    if len(via)>4||req.URL.Scheme!="https"||req.URL.User!=nil||!strings.HasSuffix(req.URL.Hostname(),".githubusercontent.com"){return redirectDenied}
    return nil
}

// Retry only the public GET, starting at the original URL for a new signed
// redirect. Activation and user operations are never replayed.
func download(ctx context.Context,address string,limit int,exact bool)([]byte,error){
    ctx,cancel:=context.WithTimeout(ctx,75*time.Second);defer cancel()
    return fetch(ctx,address,limit,exact,downloadTransport,350*time.Millisecond)
}

func downloadTransport(attempt int)http.RoundTripper{
    if attempt==0{return http.DefaultTransport}
    base,ok:=http.DefaultTransport.(*http.Transport);if !ok{return http.DefaultTransport}
    tr:=base.Clone()
    tr.Protocols=new(http.Protocols)
    tr.Protocols.SetHTTP1(true)
    tr.DisableKeepAlives=true
    return tr
}

func fetch(ctx context.Context,address string,limit int,exact bool,transport func(int)http.RoundTripper,delay time.Duration)([]byte,error){
    stage:="release metadata";if exact{stage="plugin archive"}
    for attempt:=0;;attempt++{
        if attempt>0{
            select{case <-ctx.Done():return nil,ctx.Err();case <-time.After(delay*time.Duration(attempt)):}
        }
        if ctx.Err()!=nil{return nil,ctx.Err()}
        client:=&http.Client{Transport:transport(attempt),Timeout:30*time.Second,CheckRedirect:checkRedirect}
        data,host,cause,retry:=fetchOnce(ctx,client,address,limit,exact)
        if cause==""{return data,nil}
        if ctx.Err()!=nil{return nil,ctx.Err()}
        if !retry||attempt==2{
            return nil,fmt.Errorf("MOBILE_PLUGIN_DOWNLOAD: %s at %s: %s (attempts: %d)",stage,host,cause,attempt+1)
        }
    }
}

func fetchOnce(ctx context.Context,client *http.Client,address string,limit int,exact bool)([]byte,string,string,bool){
    req,err:=http.NewRequestWithContext(ctx,http.MethodGet,address,nil)
    if err!=nil{return nil,"GitHub","invalid release URL",false}
    host:=req.URL.Hostname()
    resp,err:=client.Do(req)
    if err!=nil{
        // Never include the signed redirect URL, proxy credentials or raw error.
        var u *url.Error
        if errors.As(err,&u){
            if location,e:=url.Parse(u.URL);e==nil&&strings.HasSuffix(location.Hostname(),".githubusercontent.com"){host=location.Hostname()}
        }
        reason,retry:=downloadFailure(err)
        return nil,host,reason,retry
    }
    defer resp.Body.Close()
    host=resp.Request.URL.Hostname()
    if code:=resp.StatusCode;code!=http.StatusOK{
        return nil,host,fmt.Sprintf("HTTP %d",code),code==408||code==500||code==502||code==503||code==504
    }
    data,err:=io.ReadAll(io.LimitReader(resp.Body,int64(limit)+1))
    if err!=nil{reason,retry:=downloadFailure(err);return nil,host,reason,retry}
    if len(data)>limit{return nil,host,"response exceeds expected size",false}
    if exact&&len(data)<limit{return nil,host,"incomplete download",true}
    return data,host,"",false
}

func downloadFailure(err error)(string,bool){
    var dns *net.DNSError
    var certificate *tls.CertificateVerificationError
    var network net.Error
    switch{
    case errors.Is(err,redirectDenied):return "untrusted release redirect",false
    case errors.As(err,&certificate):return "TLS certificate verification failed",false
    case errors.As(err,&dns):return "DNS lookup failed",!dns.IsNotFound
    case errors.As(err,&network)&&network.Timeout():return "request timed out",true
    case errors.Is(err,io.EOF)||errors.Is(err,io.ErrUnexpectedEOF):return "connection closed early",true
    case errors.Is(err,syscall.ECONNRESET)||errors.Is(err,syscall.EPIPE):return "connection reset",true
    case errors.Is(err,syscall.ECONNREFUSED):return "connection refused",true
    case errors.Is(err,syscall.ENETUNREACH)||errors.Is(err,syscall.EHOSTUNREACH):return "host unreachable",true
    case strings.Contains(err.Error(),"http2:"):return "HTTP/2 transport interrupted",true
    }
    return "request failed before completion",false
}
