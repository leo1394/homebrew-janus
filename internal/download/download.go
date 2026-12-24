package download

import (
    "bytes"
    "context"
    "errors"
    "fmt"
    "io"
    "math/rand/v2"
    "net/url"
    "os"
    "regexp"
    "strconv"
    "strings"
    "time"

    "golang.org/x/term"
)

type Asset struct{
    URL, SHA256 string
    Slot string // Stable, caller-owned cache name for one product and architecture.
    Label string // Display name and version, never a signed URL.
    Size int64 // Zero if only an upper bound is published.
    Limit int64
}

type transfer struct{
    asset Asset
    file *os.File
    metadata bytes.Buffer
    out io.Writer
    exchange exchange
    delay time.Duration
}

func terminal(w io.Writer)io.Writer{
    if f,ok:=w.(*os.File);ok&&term.IsTerminal(int(f.Fd())){return w}
    return nil
}

// Metadata always comes from the server. Only digest-pinned archives are cached.
func Metadata(ctx context.Context,address string)([]byte,error){
    ctx,cancel:=context.WithTimeout(ctx,2*time.Minute);defer cancel()
    t:=transfer{asset:Asset{URL:address,Limit:1<<20},exchange:runCurl,delay:time.Second}
    if err:=t.run(ctx);err!=nil{return nil,err}
    return t.metadata.Bytes(),nil
}

const maxAttempts=5

func retryDelay(base time.Duration,attempt int)time.Duration{
    if base<=0{return 0}
    window:=base<<(attempt-1)
    return window+time.Duration(rand.Int64N(int64(window)))
}

func (t *transfer)run(ctx context.Context)error{
    if !validURL(t.asset.URL,false){return errors.New("untrusted release URL")}
    for attempt:=1;attempt<=maxAttempts;attempt++{
        if ctx.Err()!=nil{return ctx.Err()}
        t.metadata.Reset()
        var offset int64
        if t.file!=nil{
            n,err:=t.file.Seek(0,io.SeekEnd);if err!=nil{return err}
            offset=n
            if t.out!=nil{
                if offset>0{fmt.Fprintf(t.out,"==> Resuming %s at %.2f MiB\n",t.asset.Label,float64(offset)/(1<<20))
                }else{fmt.Fprintln(t.out,"==> Downloading",t.asset.Label)}
            }
        }
        r:=request{address:t.asset.URL,offset:offset,limit:t.asset.Limit,retry:attempt>1}
        host,err:=t.get(ctx,r)
        if ctx.Err()!=nil{return ctx.Err()}
        if err==nil{return nil}
        var cause failure
        if !errors.As(err,&cause)||!cause.retry||attempt==maxAttempts{
            return fmt.Errorf("at %s: %w (attempts: %d)",host,err,attempt)
        }
        wait:=retryDelay(t.delay,attempt)
        if t.out!=nil{fmt.Fprintf(t.out,"==> %s at %s, retrying in %s (%d/%d)\n",cause.reason,host,wait.Round(100*time.Millisecond),attempt+1,maxAttempts)}
        select{case <-ctx.Done():return ctx.Err();case <-time.After(wait):}
    }
    return errors.New("download attempts exhausted")
}

func (t *transfer)get(ctx context.Context,r request)(string,error){
    for hop:=0;;hop++{
        u,_:=url.Parse(r.address)
        var next string
        err:=t.exchange(ctx,r,func(res response)error{
            switch res.status{
            case 301,302,303,307,308:
                if hop>=4||!validURL(res.location,true){return errors.New("untrusted release redirect")}
                next=res.location
                return nil
            case 200,206:
                if r.head{return nil}
                return t.receive(res,r.offset)
            case 416:
                if r.offset>0{return t.reset("server rejected download offset")}
            }
            code:=res.status
            return failure{fmt.Sprintf("HTTP %d",code),code==408||code==429||code==500||code==502||code==503||code==504}
        })
        if err!=nil||next==""{return u.Hostname(),err}
        r.address=next
    }
}

func (t *transfer)reset(reason string)error{
    if err:=t.file.Truncate(0);err!=nil{return err}
    return failure{reason,true}
}

var byteRange=regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)

func (t *transfer)receive(res response,offset int64)error{
    limit,total:=t.asset.Limit,t.asset.Size
    if total>0{limit=total}
    if res.status==206{
        parts:=byteRange.FindStringSubmatch(res.contentRange)
        if offset==0{return errors.New("unexpected partial response")}
        if parts==nil{return t.reset("invalid download range")}
        start,e1:=strconv.ParseInt(parts[1],10,64)
        end,e2:=strconv.ParseInt(parts[2],10,64)
        size,e3:=strconv.ParseInt(parts[3],10,64)
        if e1!=nil||e2!=nil||e3!=nil||start!=offset||end<start||end!=size-1||size>limit||total>0&&size!=total{
            return t.reset("invalid download range")
        }
        total=size
    }else if offset>0{
        // Range ignored. Replace the partial file instead of appending a second copy.
        if err:=t.file.Truncate(0);err!=nil{return err}
        if _,err:=t.file.Seek(0,io.SeekStart);err!=nil{return err}
        offset=0
    }
    if res.length>limit-offset{return errors.New("response exceeds size limit")}
    if total==0&&res.length>=0{total=offset+res.length}
    var dst io.Writer=&t.metadata
    if t.file!=nil{dst=t.file}
    if t.out!=nil{
        p:=&progress{out:t.out,done:offset,total:total}
        dst=io.MultiWriter(dst,p)
        defer func(){p.show();fmt.Fprintln(t.out)}()
    }
    n,err:=io.Copy(dst,io.LimitReader(res.body,limit-offset+1))
    if err!=nil{return err}
    if n>limit-offset{
        if t.file!=nil{_ = t.file.Truncate(0)}
        return errors.New("response exceeds size limit")
    }
    if total>0&&offset+n!=total||res.length>=0&&n!=res.length{return failure{"incomplete download",true}}
    return nil
}

type progress struct{out io.Writer;done,total int64;last time.Time}
func(p *progress)Write(b []byte)(int,error){
    p.done+=int64(len(b))
    if time.Since(p.last)>=200*time.Millisecond{p.show()}
    return len(b),nil
}
func(p *progress)show(){
    p.last=time.Now()
    if p.total>0{
        n:=min(int(p.done*20/p.total),20)
        fmt.Fprintf(p.out,"\r    [%-20s] %5.1f%%  %.2f / %.2f MiB",strings.Repeat("#",n),100*float64(p.done)/float64(p.total),float64(p.done)/(1<<20),float64(p.total)/(1<<20))
    }else{fmt.Fprintf(p.out,"\r    %.2f MiB",float64(p.done)/(1<<20))}
}

// Probe follows the same allowlisted redirect chain without downloading an archive.
func Probe(ctx context.Context,address string)error{
    if !validURL(address,false){return errors.New("untrusted release URL")}
    ctx,cancel:=context.WithTimeout(ctx,45*time.Second);defer cancel()
    t:=transfer{exchange:runCurl}
    host,err:=t.get(ctx,request{address:address,limit:128<<20,head:true})
    if err!=nil{return fmt.Errorf("release archive download at %s: %w",host,err)}
    return nil
}
