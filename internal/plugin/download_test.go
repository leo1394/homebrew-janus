//go:build darwin && !janus_no_plugins

package plugin

import (
    "context"
    "crypto/sha256"
    "crypto/tls"
    "fmt"
    "errors"
    "io"
    "net/http"
    "os"
    "strings"
    "syscall"
    "testing"
)

type roundTrip func(*http.Request)(*http.Response,error)
func(f roundTrip)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}

func TestDownloadRetryAndRedaction(t *testing.T){
    const address="https://github.com/example/releases/download/v1.0.0/plugin"
    for _,tc:=range []struct{kind string;attempts int;reason string}{
        {"reset",2,""},{"short",2,""},{"busy",2,""},{"unavailable",3,"connection closed early"},
        {"denied",1,"HTTP 403"},{"redirect",1,"untrusted release redirect"},{"size",1,"exceeds expected size"},
        {"certificate",1,"TLS certificate verification failed"},
    }{
        t.Run(tc.kind,func(t *testing.T){
            count:=0
            transport:=func(attempt int)http.RoundTripper{
                count++
                return roundTrip(func(req *http.Request)(*http.Response,error){
                    response:=&http.Response{Request:req,Header:http.Header{},StatusCode:200,Body:io.NopCloser(strings.NewReader("ok"))}
                    if req.URL.Host=="github.com"{
                        if req.URL.String()!=address{t.Fatal("wrong retry URL")}
                        target:="release-assets.githubusercontent.com";if tc.kind=="redirect"{target="example.org"}
                        response.StatusCode=302
                        response.Header.Set("Location","https://"+target+"/asset?private-token")
                        return response,nil
                    }
                    if tc.kind=="unavailable"{return nil,io.ErrUnexpectedEOF}
                    if attempt==0{
                        switch tc.kind{
                        case "reset":return nil,syscall.ECONNRESET
                        case "busy":response.StatusCode=503
                        case "denied":response.StatusCode=403
                        case "certificate":return nil,&tls.CertificateVerificationError{Err:errors.New("private-token")}
                        case "short":response.Body=io.NopCloser(strings.NewReader("o"))
                        case "size":response.Body=io.NopCloser(strings.NewReader("too long"))
                        }
                    }
                    return response,nil
                })
            }
            data,e:=fetch(context.Background(),address,2,true,transport,0)
            if count!=tc.attempts{t.Fatalf("attempts %d, error %v",count,e)}
            if tc.reason==""{if e!=nil||string(data)!="ok"{t.Fatal(e)};return}
            if e==nil||!strings.Contains(e.Error(),tc.reason)||strings.Contains(e.Error(),"private-token"){t.Fatal("unexpected diagnostic")}
        })
    }
}

func TestDownloadCancellation(t *testing.T){
    ctx,cancel:=context.WithCancel(context.Background())
    calls:=0
    _,err:=fetch(ctx,"https://api.github.com/example",128,false,func(attempt int)http.RoundTripper{
        calls++
        return roundTrip(func(*http.Request)(*http.Response,error){cancel();return nil,io.EOF})
    },0)
    if calls!=1||!errors.Is(err,context.Canceled){t.Fatal(calls,err)}
}

// Optional release smoke check. Never install an asset or touch the user's store.
func TestPublishedMobileDownload(t *testing.T){
    if os.Getenv("JANUS_TEST_MOBILE_DOWNLOAD")!="1"{t.Skip("requires GitHub network access")}
    a,err:=latest(t.Context());if err!=nil{t.Fatal(err)}
    data,err:=download(t.Context(),a.URL,a.Size,true);if err!=nil{t.Fatal(err)}
    if fmt.Sprintf("%x",sha256.Sum256(data))!=a.Digest{t.Fatal("unexpected plugin SHA-256")}
    t.Logf("verified Janus Mobile %s (%d bytes)",a.Version,len(data))
}
