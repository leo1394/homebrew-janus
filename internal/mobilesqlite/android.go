package mobilesqlite

import (
    "bufio"
    "bytes"
    "context"
    "crypto/rand"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os/exec"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

var worker []byte
var unavailable=errors.New("SQL_EXECUTOR_UNAVAILABLE")

type native struct{
    cmd *exec.Cmd
    in io.WriteCloser
    out *bufio.Reader
    seq int
    cleanup func()
}

func (s *Session) adb(ctx context.Context,args ...string)([]byte,error){
    return s.runtime.Run(ctx,s.tool,append([]string{"-s",s.device.Preferred().Target},args...)...)
}

func (s *Session) runAs(args ...string)[]string{
    return append([]string{"shell","-T","run-as",s.App,"--user",s.User},args...)
}

func (s *Session) deploy(ctx context.Context)(*native,error){
    if len(worker)==0{return nil,unavailable}
    abi,err:=s.adb(ctx,"shell","getprop","ro.product.cpu.abi")
    if err!=nil{return nil,lost}
    if strings.TrimSpace(string(abi))!="arm64-v8a"{return nil,unavailable}
    api,err:=s.adb(ctx,"shell","getprop","ro.build.version.sdk")
    if err!=nil{return nil,lost}
    level,err:=strconv.Atoi(strings.TrimSpace(string(api)))
    if err!=nil{return nil,protocol}
    if level<26{return nil,unavailable}
    if !s.approve("Temporarily deploy the verified SQLite helper under the app debug identity and remove it on exit?"){return nil,errors.New("APPROVAL_CANCELLED")}
    var salt [16]byte
    if _,err=rand.Read(salt[:]);err!=nil{return nil,err}
    path:="code_cache/janus-"+hex.EncodeToString(salt[:])
    n:=&native{cleanup:func(){
        cleanup,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
        s.adb(cleanup,s.runAs("rm","-f",path)...)
    }}
    ready:=false
    defer func(){if !ready{n.cleanup()}}()
    script:="'umask 077; test -d code_cache && test ! -L code_cache && set -C && cat >"+path+" && chmod 0500 "+path+" && sha256sum "+path+"'"
    install:=exec.CommandContext(ctx,s.tool,append([]string{"-s",s.device.Preferred().Target},s.runAs("sh","-c",script)...)...)
    install.Stdin=bytes.NewReader(worker)
    data,err:=install.Output()
    if err!=nil{return nil,denied}
    if !strings.HasPrefix(string(data),fmt.Sprintf("%x ",sha256.Sum256(worker))){return nil,protocol}
    args:=append([]string{"-s",s.device.Preferred().Target},s.runAs(path)...)
    n.cmd=exec.Command(s.tool,args...)
    if n.in,err=n.cmd.StdinPipe();err!=nil{return nil,lost}
    out,err:=n.cmd.StdoutPipe();if err!=nil{return nil,lost}
    n.out=bufio.NewReaderSize(out,engine.MaxResult+4096)
    if err=n.cmd.Start();err!=nil{return nil,lost}
    ready=true
    return n,nil
}

func (n *native) close(){
    n.in.Close()
    timer:=time.AfterFunc(time.Second,func(){n.cmd.Process.Kill()})
    n.cmd.Wait();timer.Stop()
    if n.cleanup!=nil{n.cleanup()}
}

func (n *native) call(ctx context.Context,q engine.Request,dst io.Writer)(engine.Reply,error){
    n.seq++;q.Seq=n.seq
    var r engine.Reply
    stop:=context.AfterFunc(ctx,func(){n.cmd.Process.Kill()});defer stop()
    if err:=json.NewEncoder(n.in).Encode(q);err!=nil{return r,lost}
    line,err:=n.out.ReadSlice('\n')
    if err!=nil{return r,lost}
    if json.Unmarshal(line,&r)!=nil||r.Seq!=q.Seq{return r,protocol}
    if err:=remoteError(r.Error);err!=nil{return r,err}
    if dst!=nil{
        if r.Bytes<=0||r.Bytes>engine.MaxSnapshot{return r,protocol}
        if _,err=io.CopyN(dst,n.out,r.Bytes);err!=nil{return r,lost}
    }
    return r,nil
}
