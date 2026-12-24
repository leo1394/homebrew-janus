package download

import (
    "bytes"
    "context"
    "crypto/sha256"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/metadata"
)

const origin="https://github.com/leo1394/homebrew-janus/releases/download/v1.2.3/archive.tar.gz"
const signed="https://release-assets.githubusercontent.com/file?private-token"

func fixture()Asset{
    return Asset{URL:origin,Slot:"sample-arm64",SHA256:fmt.Sprintf("%x",sha256.Sum256([]byte("abcdef"))),Size:6,Limit:20}
}

func reply(code int,body string)response{
    return response{status:code,body:strings.NewReader(body),length:int64(len(body))}
}

func TestRetryAndResume(t *testing.T){
    for _,kind:=range []string{"resume","unknown size","ignored","bad range","rejected","reset","busy","lost","forbidden","redirect","oversize","certificate","wrong digest"}{
        t.Run(kind,func(t *testing.T){
            count,hops:=0,0
            var progress bytes.Buffer
            a:=fixture()
            if kind=="unknown size"{a.Size=0}
            tr:=transfer{asset:a,out:&progress,exchange:func(ctx context.Context,r request,receive func(response)error)error{
                if r.address==origin{
                    count++
                    loc:=signed;if kind=="redirect"{loc="https://example.org/file?private-token"}
                    return receive(response{status:302,location:loc})
                }
                if r.address!=signed||count!=hops+1{t.Fatal("must restart at public URL")}
                hops++
                if kind=="lost"{return failure{"connection closed early",true}}
                if count==1{
                    switch kind{
                    case "busy":return receive(reply(503,""))
                    case "reset":return failure{"connection reset",true}
                    case "forbidden":return receive(reply(403,"private-token"))
                    case "certificate":return errors.New("TLS certificate verification failed")
                    case "oversize":return receive(reply(200,"abcdefg"))
                    case "wrong digest":return receive(reply(200,"abcdex"))
                    }
                    res:=reply(200,"abc");res.length=6
                    return receive(res)
                }
                if count==2&&kind!="reset"&&kind!="busy"{
                    if r.offset!=3{t.Fatal("offset",r.offset)}
                    if kind=="rejected"{return receive(reply(416,""))}
                    if kind=="ignored"{return receive(reply(200,"abcdef"))}
                    res:=reply(206,"def");res.contentRange="bytes 3-5/6"
                    if kind=="bad range"{res.contentRange="bytes 1-3/6"}
                    return receive(res)
                }
                if r.offset!=0{t.Fatal("expected fresh request")}
                return receive(reply(200,"abcdef"))
            }}
            root:=t.TempDir()
            data,err:=tr.archive(t.Context(),root)
            if strings.Contains(progress.String(),"private-token"){t.Fatal("progress leaked redirect")}
            reason:=map[string]string{"lost":"connection closed early","forbidden":"HTTP 403","redirect":"untrusted release redirect","oversize":"size limit","certificate":"certificate verification","wrong digest":"SHA-256 mismatch"}[kind]
            if reason!=""{
                attempts:=1;if kind=="lost"{attempts=5}
                if err==nil||!strings.Contains(err.Error(),reason)||strings.Contains(err.Error(),"private-token")||count!=attempts{t.Fatal(err,count)}
                if _,e:=os.Stat(filepath.Join(root,"Janus","downloads",a.Slot,"archive.tar.gz"));!os.IsNotExist(e){t.Fatal("published invalid cache")}
                return
            }
            attempts:=2;if kind=="bad range"||kind=="rejected"{attempts=3}
            if err!=nil||string(data)!="abcdef"||count!=attempts||!strings.Contains(progress.String(),"100.0%"){t.Fatal(err,count,progress.String())}
        })
    }
}

func TestInterruptedCacheAndLock(t *testing.T){
    root:=t.TempDir()
    a:=fixture()
    ctx,cancel:=context.WithCancel(t.Context());defer cancel()
    tr:=transfer{asset:a,exchange:func(_ context.Context,r request,receive func(response)error)error{
        concurrent:=transfer{asset:a}
        if _,err:=concurrent.archive(t.Context(),root);err==nil||!strings.Contains(err.Error(),"lock"){t.Fatal("cache not locked",err)}
        cancel()
        return receive(reply(200,"abc"))
    }}
    if _,err:=tr.archive(ctx,root);!errors.Is(err,context.Canceled){t.Fatal(err)}
    calls:=0
    tr.exchange=func(_ context.Context,r request,receive func(response)error)error{
        calls++
        if calls==1{
            if r.offset!=3{t.Fatal("lost partial download")}
            res:=reply(206,"def");res.contentRange="bytes 3-5/6"
            return receive(res)
        }
        return receive(reply(200,"abcdef"))
    }
    check:=func(want int){
        t.Helper()
        data,err:=tr.archive(t.Context(),root)
        if err!=nil||string(data)!="abcdef"||calls!=want{t.Fatal(err,calls)}
    }
    check(1);check(1)
    file:=filepath.Join(root,"Janus","downloads",a.Slot,"archive.tar.gz")
    if err:=os.WriteFile(file,[]byte("tamper"),0600);err!=nil{t.Fatal(err)}
    check(2)
    if err:=os.Remove(file);err!=nil{t.Fatal(err)}
    if err:=os.Symlink(filepath.Join(root,"elsewhere"),file);err!=nil{t.Fatal(err)}
    if _,err:=tr.archive(t.Context(),root);err==nil{t.Fatal("followed a symlink")}
}

func TestCurlBoundary(t *testing.T){
    for _,address:=range []string{"http://release-assets.githubusercontent.com","https://user@cdn.githubusercontent.com","https://x.githubusercontent.com.fake","https://x.githubusercontent.com:8080","https://cdn.githubusercontent.com/\noutput=bad"}{
        if validURL(address,true){t.Fatal("unsafe redirect")}
    }
    cmd:=curlCommand(t.Context(),request{address:signed,offset:3,limit:6,retry:true})
    args:=strings.Join(cmd.Args," ")
    if cmd.Path!="/usr/bin/curl"||cmd.Args[1]!="-q"||strings.Contains(args,"private-token")||strings.Contains(args,"--location")||!strings.Contains(args,"--range 3-")||!strings.Contains(args,"--http1.1"){t.Fatal("unsafe curl options")}
    input,err:=io.ReadAll(cmd.Stdin);if err!=nil||!bytes.Contains(input,[]byte(signed)){t.Fatal("missing URL")}
    res,err:=readHeaders(strings.NewReader("HTTP/2 103\r\n\r\nHTTP/2 206\r\ncontent-length: 3\r\nContent-Range: bytes 3-5/6\r\n\r\ndef"))
    if err!=nil||res.status!=206||res.length!=3||res.contentRange!="bytes 3-5/6"{t.Fatal(err)}
    data,err:=io.ReadAll(res.body);if err!=nil||string(data)!="def"{t.Fatal(err)}
    if _,err=readHeaders(strings.NewReader(strings.Repeat("x",65537)));err==nil{t.Fatal("oversized headers accepted")}
    if terminal(io.Discard)!=nil{t.Fatal("non-terminal progress")}
}

func TestMatchingCoreRelease(t *testing.T){
    old:=metadata.Version
    defer func(){metadata.Version=old}()
    metadata.Version="0.5.0"
    if PluginURL()!=releaseAPI+"tags/v0.5.0"||!validURL(PluginURL(),false)||!MatchingPlugin("v0.5.0","0.5.0"){t.Fatal("missing exact release")}
    if validURL(releaseAPI+"tags/v0.6.0",false)||MatchingPlugin("v0.6.0","0.6.0")||MatchingPlugin("v0.5.0","0.1.0"){t.Fatal("cross-version release accepted")}
}

func TestFerrieBinaryCache(t *testing.T){
    for arch,digest:=range ferrieDigests{
        if !validURL(ferrieBase+arch,false)||!digestName.MatchString(digest){t.Fatal(arch)}
    }
    if validURL(ferrieBase+"amd64/other",false){t.Fatal("unexpected Ferrie URL accepted")}
    root:=t.TempDir()
    a:=fixture();a.URL=ferrieBase+"arm64"
    calls:=0
    get:=func()(string,error){
        tr:=transfer{asset:a,exchange:func(_ context.Context,r request,receive func(response)error)error{
            calls++
            if r.address!=a.URL{t.Fatal(r.address)}
            return receive(reply(200,"abcdef"))
        }}
        return tr.ferrie(t.Context(),root)
    }
    path,err:=get();if err!=nil{t.Fatal(err)}
    if err=os.WriteFile(path,[]byte("broken"),0700);err!=nil{t.Fatal(err)}
    path,err=get();if err!=nil{t.Fatal(err)}
    data,err:=os.ReadFile(path);if err!=nil||string(data)!="abcdef"||calls!=1{t.Fatal(err,calls)}
    st,err:=os.Stat(path);if err!=nil||st.Mode().Perm()!=0700{t.Fatal(err)}
}

func TestPublishedFerrieDownload(t *testing.T){
    if os.Getenv("JANUS_TEST_FERRIE_DOWNLOAD")==""{t.Skip("requires a published Ferrie binary and GitHub access")}
    t.Setenv("HOME",t.TempDir())
    path,err:=Ferrie(t.Context());if err!=nil{t.Fatal(err)}
    st,err:=os.Stat(path);if err!=nil||st.Mode().Perm()!=0700{t.Fatal(err)}
}

func TestBoundedBackoffAndSanitizedDiagnostics(t *testing.T){
    for i:=1;i<maxAttempts;i++{
        low:=time.Second<<(i-1)
        if wait:=retryDelay(time.Second,i);wait<low||wait>=2*low{t.Fatal("retry outside jitter window",wait)}
    }
    for stats,want:=range map[string]string{
        "janus 0.03 0 0 0":"TCP connection",
        "janus 0.03 0.4 0 0":"TLS handshake or proxy tunnel",
        "janus 0.03 0.4 0.6 0":"HTTP response",
        "janus 0.03 0.4 0.6 0.9":"transfer",
        "private proxy URL":"connection or transfer",
    }{
        if got:=timeoutPhase(stats);got!=want{t.Fatal(got)}
    }
}
