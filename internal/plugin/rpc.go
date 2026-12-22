//go:build darwin && !janus_no_plugins

package plugin

import (
    "context"
    "crypto/rand"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "slices"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
    "golang.org/x/term"
)

var broken=errors.New("MOBILE_PLUGIN_IO: incomplete response; check operation state before retrying")
var incompatible=errors.New("MOBILE_PLUGIN_INCOMPATIBLE: run janus plugin upgrade mobile-devices")

func environment()[]string{
    env:=[]string{}
    for _,key:=range []string{"HOME","PATH","TMPDIR","TERM","LANG","LC_ALL","LC_CTYPE","NO_COLOR","ANDROID_HOME","ANDROID_SDK_ROOT","DEVELOPER_DIR"}{
        if v,ok:=os.LookupEnv(key);ok{env=append(env,key+"="+v)}
    }
    return env
}

func decodeResponse(data []byte,id string)(*mobileapi.Result,error){
    var resp mobileapi.Response
    if len(data)>mobileapi.MaxMessage||json.Unmarshal(data,&resp)!=nil||resp.ID!=id||resp.RPC!="2.0"||(resp.Result==nil)==(resp.Error==nil){return nil,broken}
    if resp.Error!=nil{return nil,errors.New(resp.Error.Message)}
    return resp.Result,nil
}

// The open executable also holds a shared lease for the lifetime of the child.
// No terminal data, app URL or user arguments appear on the command line.
func invoke(cmd *cobra.Command,lease *os.File,c mobileapi.Call)(*mobileapi.Result,error){
    // Interactive children receive terminal Ctrl-C directly. In particular,
    // SQLite uses it to cancel one query without closing the whole session.
    signals:=[]os.Signal{syscall.SIGTERM,syscall.SIGHUP}
    if c.Method=="sqlite.open"||c.Method=="sqlite.spawn"||c.Method=="device.connect"{
        interrupts:=make(chan os.Signal,1);signal.Notify(interrupts,os.Interrupt);defer signal.Stop(interrupts)
    }else{signals=append(signals,os.Interrupt)}
    ctx,stop:=signal.NotifyContext(cmd.Context(),signals...);defer stop()
    if c.Method=="plugin.info"||c.Method=="device.list"{
        var cancel context.CancelFunc;ctx,cancel=context.WithTimeout(ctx,12*time.Second);defer cancel()
    }
    id:=rand.Text()
    request,err:=json.Marshal(mobileapi.Request{RPC:"2.0",ID:id,Method:c.Method,Params:c})
    if err!=nil||len(request)>mobileapi.MaxMessage{return nil,errors.New("mobile request too large")}
    in,writer,err:=os.Pipe();if err!=nil{return nil,err};defer in.Close();defer writer.Close()
    reader,out,err:=os.Pipe();if err!=nil{return nil,err};defer reader.Close();defer out.Close()
    parent,life,err:=os.Pipe();if err!=nil{return nil,err};defer parent.Close();defer life.Close()
    child:=exec.CommandContext(ctx,lease.Name())
    child.Env=environment()
    child.ExtraFiles=[]*os.File{in,out,lease,parent}
    child.WaitDelay=3*time.Second
    child.Cancel=func()error{return child.Process.Signal(syscall.SIGTERM)}
    if c.Method!="plugin.info"{
        child.Stderr=cmd.ErrOrStderr()
        if c.Method!="device.list"{
            child.Stdin=cmd.InOrStdin();child.Stdout=cmd.OutOrStdout()
            if f,ok:=child.Stdin.(*os.File);ok&&term.IsTerminal(int(f.Fd())){
                if state,e:=term.GetState(int(f.Fd()));e==nil{defer term.Restore(int(f.Fd()),state)}
            }
        }
    }
    if err=child.Start();err!=nil{return nil,broken}
    in.Close();out.Close();parent.Close()
    sent:=make(chan error,1)
    go func(){_,e:=writer.Write(request);writer.Close();sent<-e}()
    data,readErr:=io.ReadAll(io.LimitReader(reader,mobileapi.MaxMessage+1));reader.Close()
    if len(data)>mobileapi.MaxMessage{child.Process.Kill()}
    err=child.Wait()
    if <-sent!=nil||err!=nil||readErr!=nil||ctx.Err()!=nil{return nil,broken}
    return decodeResponse(data,id)
}

func handshake(cmd *cobra.Command,lease *os.File,v version)error{
    res,err:=invoke(cmd,lease,mobileapi.Call{Method:"plugin.info"});if err!=nil{return err}
    info:=res.Info
    if info==nil||info.Protocol!=mobileapi.Protocol||info.Version!=v.Version||info.Arch!=v.Arch||info.OS!="darwin"||info.WorkerSHA256!=v.WorkerSHA256{return incompatible}
    for _,method:=range mobileapi.Methods{if !slices.Contains(info.Methods,method){return incompatible}}
    return nil
}

func (m *Manager)Run(cmd *cobra.Command,c mobileapi.Call)([]janus.Device,error){
    if !supported(){return nil,unsupported}
    if !slices.Contains(mobileapi.Methods,c.Method){return nil,incompatible}
    s,err:=storeRoot();if err!=nil||filepath.Clean(s)!=filepath.Clean(m.root){
        if _,e:=m.read();errors.Is(e,missing){return nil,missing}
        return nil,errors.New("mobile-devices plugin requires the current user's Janus store")
    }
    lease,v,err:=m.acquire()
    if errors.Is(err,missing)&&interactive(cmd,c){
        if err=m.install(cmd,false,true);err!=nil{return nil,err}
        lease,v,err=m.acquire()
    }
    if err!=nil{return nil,err};defer lease.Close()
    if err=handshake(cmd,lease,v);err!=nil{return nil,err}
    result,err:=invoke(cmd,lease,c);if err!=nil{return nil,err}
    for _,d:=range result.Devices{
        if d.Platform!="ios"&&d.Platform!="android"&&(d.Platform!="database"||d.Type!="sqlite"){return nil,fmt.Errorf("%w: invalid device type",broken)}
    }
    return result.Devices,nil
}
