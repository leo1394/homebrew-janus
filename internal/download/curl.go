// Package download fetches public Janus releases. It never installs or runs them.
package download

import (
    "bufio"
    "bytes"
    "context"
    "errors"
    "fmt"
    "io"
    "net/url"
    "os/exec"
    "regexp"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/metadata"
)

const releaseAPI="https://api.github.com/repos/leo1394/homebrew-janus/releases/"
const LatestURL=releaseAPI+"latest"

var releaseVersion=regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")

// Released CLIs resolve plugins from their own tag, even after a newer Core ships.
func PluginURL()string{
    if !releaseVersion.MatchString(metadata.Version){return LatestURL}
    return releaseAPI+"tags/v"+metadata.Version
}

func MatchingPlugin(tag,version string)bool{
    return MatchingTarget(tag,version,metadata.Version)
}

func MatchingTarget(tag,version,target string)bool{
    return tag=="v"+version&&releaseVersion.MatchString(version)&&(!releaseVersion.MatchString(target)||version==target)
}

type failure struct{reason string;retry bool}
func(e failure)Error()string{return e.reason}

func curlError(err error)error{
    var exit *exec.ExitError
    if !errors.As(err,&exit){return errors.New("system curl unavailable")}
    // Never forward stderr, which can include signed URLs or proxy credentials.
    switch exit.ExitCode(){
    case 5,6:return failure{"DNS lookup failed",true}
    case 7:return failure{"connection failed",true}
    case 16,92:return failure{"HTTP/2 transport interrupted",true}
    case 18,52,55,56:return failure{"connection closed early",true}
    case 28:return failure{"connection or transfer timed out",true}
    case 35:return failure{"TLS handshake failed",true}
    case 60,77:return errors.New("TLS certificate verification failed")
    case 63:return errors.New("response exceeds size limit")
    }
    return fmt.Errorf("system curl exited with code %d",exit.ExitCode())
}

type request struct{
    address string
    offset,limit int64
    retry,head bool
}

func validURL(address string,redirect bool)bool{
    if strings.ContainsAny(address,"\r\n\t \"\\"){return false}
    u,err:=url.Parse(address)
    if err!=nil||u.Scheme!="https"||u.User!=nil||u.Port()!=""||u.Fragment!=""{return false}
    if redirect{return strings.HasSuffix(u.Hostname(),".githubusercontent.com")}
    if address==ferrieBase+"arm64"||address==ferrieBase+"amd64"{return true}
    return address==LatestURL||address==PluginURL()||strings.HasPrefix(address,metadata.Repository+"/releases/download/")
}

func curlCommand(ctx context.Context,r request)*exec.Cmd{
    args:=[]string{"-q","--silent","--globoff","--proto","=https","--suppress-connect-headers","--dump-header","-",
        "--connect-timeout","20","--speed-limit","1024","--speed-time","60",
        "--write-out","%{stderr}janus %{time_namelookup} %{time_connect} %{time_appconnect} %{time_starttransfer}",
        "--max-filesize",strconv.FormatInt(r.limit,10)}
    if r.head{args=append(args,"--head","--output","/dev/null")}
    if r.retry{args=append(args,"--http1.1")}
    if r.offset>0{args=append(args,"--range",fmt.Sprintf("%d-",r.offset))}
    // Manually approve each hop. Keep signed locations out of argv and disk.
    cmd:=exec.CommandContext(ctx,"/usr/bin/curl",append(args,"--config","-")...)
    cmd.Stdin=strings.NewReader("url = \""+r.address+"\"\n")
    cmd.WaitDelay=2*time.Second
    return cmd
}

type response struct{
    status int
    location,contentRange string
    length int64
    body io.Reader
}

// curl already decodes chunk framing. Only consume the bounded response headers.
func readHeaders(stream io.Reader)(response,error){
    reader:=bufio.NewReaderSize(stream,64<<10)
    remaining:=64<<10
    var res response
    for {
        line,err:=reader.ReadSlice('\n')
        remaining-=len(line)
        if remaining<0||err==bufio.ErrBufferFull{return res,errors.New("response headers too large")}
        if err!=nil{return res,failure{"connection closed early",true}}
        text:=strings.TrimRight(string(line),"\r\n")
        if res.status==0{
            fields:=strings.Fields(text)
            if len(fields)<2||!strings.HasPrefix(fields[0],"HTTP/"){return res,errors.New("invalid HTTP response")}
            code,e:=strconv.Atoi(fields[1])
            if e!=nil||code<100||code>599{return res,errors.New("invalid HTTP status")}
            res=response{status:code,length:-1,body:reader}
        }else if text==""{
            if res.status<200{res.status=0;continue}
            return res,nil
        }else{
            name,value,_:=strings.Cut(text,":")
            value=strings.TrimSpace(value)
            switch strings.ToLower(name){
            case "location":res.location=value
            case "content-range":res.contentRange=value
            case "content-length":
                n,e:=strconv.ParseInt(value,10,64)
                if e!=nil||n<0{return res,errors.New("invalid response size")}
                res.length=n
            }
        }
    }
}

type exchange func(context.Context,request,func(response)error)error

// Only parse fixed numerical curl telemetry. Never return raw stderr, URLs or proxy details.
func timeoutPhase(stats string)string{
    var dns,tcp,tls,first float64
    if n,err:=fmt.Sscanf(stats,"janus %f %f %f %f",&dns,&tcp,&tls,&first);n!=4||err!=nil{return "connection or transfer"}
    switch{
    case first>0:return "transfer"
    case tls>0:return "HTTP response"
    case tcp>0:return "TLS handshake or proxy tunnel"
    case dns>0:return "TCP connection"
    default:return "DNS lookup or connection"
    }
}

func runCurl(ctx context.Context,r request,receive func(response)error)error{
    cmd:=curlCommand(ctx,r)
    var stats bytes.Buffer
    cmd.Stderr=&stats
    pipe,err:=cmd.StdoutPipe();if err!=nil{return errors.New("cannot open curl output")}
    if err=cmd.Start();err!=nil{return errors.New("cannot start /usr/bin/curl")}
    res,headerErr:=readHeaders(pipe)
    if headerErr==nil{err=receive(res)}
    if err!=nil||res.status!=200&&res.status!=206{_ = pipe.Close()}
    exit:=cmd.Wait()
    if ctx.Err()!=nil{return ctx.Err()}
    if cmd.ProcessState!=nil&&cmd.ProcessState.ExitCode()==28{
        return failure{timeoutPhase(stats.String())+" timed out",true}
    }
    if err!=nil{return err}
    if exit!=nil&&(headerErr!=nil||res.status==200||res.status==206){return curlError(exit)}
    return headerErr
}
