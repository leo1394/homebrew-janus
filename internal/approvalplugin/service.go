//go:build (darwin || linux) && !janus_no_plugins

package approvalplugin

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "runtime"
    "strconv"
    "strings"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

func(h transportHost)plist()string{
    return filepath.Join(h.dir,"..","..","LaunchAgents","com.janus.ai.approval.dev.agent.plist")
}

func(h transportHost)prepare()error{
    if runtime.GOOS=="linux"{
        if _,err:=regular("/etc/janus-ssh/phone-owner",true);err==nil{
            for _,path:=range []string{"/etc/janus-approval/trusted-phone","/etc/systemd/system/janus-approval.service","/etc/janus-approval/server.crt"}{
                if _,e:=regular(path,true);e!=nil{return invalid}
            }
            return nil
        }
        for _,path:=range []string{"/usr/local/libexec/janus-approval-core","/etc/systemd/system/janus-approval-core.service","/etc/systemd/system/janus-approval.service","/etc/systemd/system/janus-approval.socket"}{
            if _,e:=regular(path,true);e!=nil{return errors.New("provision Ubuntu Core, systemd units and trust anchor before installing approval")}
        }
        return nil
    }
    _,e:=os.Lstat(h.dir)
    fresh:=os.IsNotExist(e)
    if fresh{
        if err:=os.MkdirAll(h.dir,0700);err!=nil{return err}
        host,err:=os.Hostname();if err!=nil{return err}
        host=strings.Split(host,".")[0]
        if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$").MatchString(host){return errors.New("invalid local hostname")}
        config,_:=json.Marshal(map[string]string{"Host":host,"PhoneIP":"gateway"})
        if err=atomic(filepath.Join(h.dir,"config.json"),config,0600);err!=nil{return err}
    }
    st,err:=os.Lstat(h.dir)
    if err!=nil||!st.IsDir()||st.Mode().Perm()!=0700{return invalid}
    if _,e=regular(filepath.Join(h.dir,"config.json"),true);e!=nil{return errors.New("existing approval directory has no trusted configuration")}
    lock,err:=api.TransportLock(h.dir,h.uid,false)
    if err!=nil{return err}
    lock.Close()
    if err=os.MkdirAll(filepath.Dir(h.binary()),0700);err!=nil{return err}
    if _,err=os.Lstat(h.plist());err==nil{return nil}else if !os.IsNotExist(err){return err}
    if retired:=filepath.Join(h.dir,"disabled-agent.plist");!fresh{
        if _,e:=regular(retired,true);e==nil{return os.Rename(retired,h.plist())}
    }
    if err=os.MkdirAll(filepath.Dir(h.plist()),0700);err!=nil{return err}
    job:=map[string]any{"Label":"com.janus.ai.approval.dev.agent","ProgramArguments":[]string{h.binary(),"serve"},
        "RunAtLoad":true,"KeepAlive":true,"ThrottleInterval":5,"StandardErrorPath":filepath.Join(h.dir,"agent.log")}
    raw,_:=json.Marshal(job)
    cmd:=exec.Command("/usr/bin/plutil","-convert","xml1","-o","-","-")
    cmd.Stdin=strings.NewReader(string(raw))
    xml,err:=cmd.Output();if err!=nil{return err}
    return atomic(h.plist(),xml,0600)
}

func(h transportHost)start()error{
    ctx,cancel:=context.WithTimeout(context.Background(),35*time.Second);defer cancel()
    if runtime.GOOS=="linux"{
        if exec.CommandContext(ctx,"/usr/bin/systemctl","enable","--now","janus-approval.service").Run()!=nil{return errors.New("failed to start janus-approval.service")}
    }else{
        label:=h.label()
        if exec.CommandContext(ctx,"/bin/launchctl","print",label).Run()==nil{
            if exec.CommandContext(ctx,"/bin/launchctl","kickstart","-k",label).Run()!=nil{return ErrService}
        }else if exec.CommandContext(ctx,"/bin/launchctl","bootstrap","gui/"+strconv.Itoa(int(h.uid)),h.plist()).Run()!=nil{return ErrService}
    }
    for{
        if _,err:=h.status();err==nil{return nil}
        select{case <-ctx.Done():return fmt.Errorf("%w: service did not start",ErrService);case <-time.After(250*time.Millisecond):}
    }
}

func(h transportHost)stop()error{
    ctx,cancel:=context.WithTimeout(context.Background(),25*time.Second);defer cancel()
    if runtime.GOOS=="linux"{
        return exec.CommandContext(ctx,"/usr/bin/systemctl","disable","--now","janus-approval.service").Run()
    }
    if err:=exec.CommandContext(ctx,"/bin/launchctl","bootout",h.label()).Run();err!=nil{return err}
    return os.Rename(h.plist(),filepath.Join(h.dir,"disabled-agent.plist"))
}
