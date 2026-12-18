// janus-mobile handles one request. Descriptors 3 and 4 carry JSON-RPC.
// The user's terminal remains available to selectors, adb and SQLite.
package main

import (
    "context"
    "encoding/json"
    "errors"
    "io"
    "os"
    "os/signal"
    "runtime"
    "slices"
    "syscall"

    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/mobilecli"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/spf13/cobra"
)

func handle(req mobileapi.Request)(*mobileapi.Result,error){
    if req.Method=="plugin.info"{
        return &mobileapi.Result{Info:&mobileapi.Info{
            Protocol:mobileapi.Protocol,Version:metadata.Version,OS:runtime.GOOS,Arch:runtime.GOARCH,
            WorkerSHA256:mobilesqlite.WorkerSHA256,Methods:mobileapi.Methods,
        }},nil
    }
    if !slices.Contains(mobileapi.Methods,req.Method){return nil,errors.New("unsupported mobile method")}
    s,err:=store.Default();if err!=nil{return nil,err}
    // Keep SIGINT under the interactive shell's control. EOF on fd 6 means
    // Core disappeared, including abrupt termination without a signal.
    signals:=[]os.Signal{syscall.SIGTERM,syscall.SIGHUP,syscall.SIGPIPE}
    if req.Method!="sqlite.open"&&req.Method!="sqlite.spawn"&&req.Method!="device.connect"{signals=append(signals,os.Interrupt)}
    ctx,cancel:=signal.NotifyContext(context.Background(),signals...);defer cancel()
    parent:=os.NewFile(6,"parent");if parent==nil{return nil,errors.New("missing parent pipe")}
    defer parent.Close()
    go func(){var b [1]byte;parent.Read(b[:]);cancel()}()
    cmd:=&cobra.Command{};cmd.SetContext(ctx)
    req.Params.Method=req.Method
    devices,err:=mobilecli.New(mobile.New(s.Root)).Run(cmd,req.Params)
    if err!=nil{return nil,err}
    return &mobileapi.Result{Devices:devices},nil
}

func main(){
    if len(os.Args)!=1{os.Exit(2)}
    in:=os.NewFile(3,"request");out:=os.NewFile(4,"response")
    if in==nil||out==nil{os.Exit(2)}
    syscall.CloseOnExec(4);syscall.CloseOnExec(5);syscall.CloseOnExec(6)
    data,err:=io.ReadAll(io.LimitReader(in,mobileapi.MaxMessage+1));in.Close()
    var req mobileapi.Request
    if err!=nil||len(data)>mobileapi.MaxMessage||json.Unmarshal(data,&req)!=nil||req.RPC!="2.0"||req.ID==""{os.Exit(2)}
    result,e:=handle(req)
    resp:=mobileapi.Response{RPC:"2.0",ID:req.ID,Result:result}
    if e!=nil{resp.Error=&mobileapi.Failure{Code:-32001,Message:e.Error()}}
    if json.NewEncoder(out).Encode(resp)!=nil{os.Exit(1)}
    out.Close()
}
