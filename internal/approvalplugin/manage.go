//go:build (darwin || linux) && !janus_no_plugins

package approvalplugin

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strconv"
    "syscall"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
)

type installation struct{Current,Previous release}

func(h transportHost)binary()string{
    if runtime.GOOS=="linux"{return "/usr/local/libexec/janus-approval"}
    // Both layouts predate the plugin. Keep the existing LaunchAgent path.
    legacy:=filepath.Join(h.dir,"janus-approval")
    if _,err:=os.Lstat(legacy);err==nil{return legacy}
    if _,err:=os.Lstat(legacy+".plugin");err==nil{return legacy}
    current:=filepath.Join(h.dir,"libexec","janus-approval")
    if _,err:=os.Lstat(current);os.IsNotExist(err){
        // A retained LaunchAgent keeps its original path across remove/install.
        for _,plist:=range []string{h.plist(),filepath.Join(h.dir,"disabled-agent.plist")}{
            if _,e:=os.Lstat(plist);e!=nil{continue}
            value,e:=exec.Command("/usr/bin/plutil","-extract","ProgramArguments.0","raw","-o","-",plist).Output()
            if e==nil&&string(bytes.TrimSuffix(value,[]byte("\n")))==legacy{return legacy}
        }
    }
    return current
}

func regular(path string,protected bool)([]byte,error){
    f,err:=os.OpenFile(path,os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if err!=nil{return nil,err}
    defer f.Close()
    st,err:=f.Stat()
    if err!=nil||!st.Mode().IsRegular()||st.Size()<1||st.Size()>maxSize{return nil,invalid}
    if protected{
        owner:=uint32(os.Getuid())
        if runtime.GOOS=="linux"{owner=0}
        if st.Sys().(*syscall.Stat_t).Uid!=owner||st.Mode().Perm()&0022!=0{return nil,invalid}
    }
    b,err:=io.ReadAll(io.LimitReader(f,maxSize+1))
    if err!=nil||int64(len(b))!=st.Size(){return nil,invalid}
    return b,nil
}

func state(path string)(installation,error){
    var s installation
    raw,err:=regular(path+".plugin",true)
    if os.IsNotExist(err){return s,Missing}
    if err!=nil||len(raw)>2048||json.Unmarshal(raw,&s)!=nil{return s,invalid}
    return s,nil
}

func atomic(path string,b []byte,mode os.FileMode)error{
    f,err:=os.CreateTemp(filepath.Dir(path),".approval-install-")
    if err!=nil{return err}
    defer os.Remove(f.Name())
    if _,err=f.Write(b);err==nil{err=f.Chmod(mode)}
    if err==nil{err=f.Sync()}
    if e:=f.Close();err==nil{err=e}
    if err!=nil{return err}
    return os.Rename(f.Name(),path)
}

func Ready()error{
    h,err:=localTransportHost();if err!=nil{return Missing}
    s,err:=h.status()
    if err!=nil{
        if _,e:=os.Lstat(h.binary());os.IsNotExist(e){return Missing}
        return ErrService
    }
    if s.Protocol!=api.Protocol||!versionPattern.MatchString(s.Version){return errors.New("APPROVAL_PLUGIN_INCOMPATIBLE: migrate or upgrade the remote-approval service")}
    return nil
}

func Render(ctx context.Context,out io.Writer,invite []byte,inline bool)error{
    h,err:=localTransportHost();if err!=nil{return err}
    path:=h.binary()
    s,err:=state(path);if err!=nil{return err}
    if _,err=verify(ctx,path,s.Current);err!=nil{return err}
    mode:="text";if inline{mode="inline"}
    ctx,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
    cmd:=exec.CommandContext(ctx,path,"--render",mode)
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    cmd.Stdin=bytes.NewReader(invite)
    cmd.Stdout=out
    if err=demote(cmd);err!=nil{return err}
    if cmd.Run()!=nil{return errors.New("remote-approval plugin could not render pairing code")}
    return nil
}

func demote(cmd *exec.Cmd)error{
    if os.Geteuid()!=0{return nil}
    h,err:=localTransportHost()
    if err!=nil||h.uid==0{return invalid}
    st,err:=os.Stat(h.dir);if err!=nil{return err}
    cmd.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:h.uid,Gid:st.Sys().(*syscall.Stat_t).Gid}}
    return nil
}

func describe(cmd *cobra.Command)error{
    out:=cmd.OutOrStdout()
    h,err:=localTransportHost()
    if err==nil{
        path:=h.binary()
        s,e:=state(path)
        if e==nil&&s.Current.Version!=""{
            if _,err=verify(cmd.Context(),path,s.Current);err!=nil{
                if cmd.Name()=="list"&&s.Current.Offline&&s.Current.SHA256!=OfflineSHA256&&errors.Is(err,invalid){
                    fmt.Fprintln(out,"remote-approval  unverified offline installation  use the matching CLI to run janus plugin info remote-approval")
                    return nil
                }
                return err
            }
            status:="unavailable"
            if runtime.GOOS=="linux"&&os.Geteuid()!=0{
                if exec.CommandContext(cmd.Context(),"/usr/bin/systemctl","is-active","--quiet","janus-approval.service").Run()==nil{status="active"}
            }else if live,e:=h.status();e==nil&&live.Protocol==api.Protocol&&live.Version==s.Current.Version{status="running"}
            fmt.Fprintf(out,"remote-approval  %s  %s/%s  service  protocol %d  %s\n",s.Current.Version,runtime.GOOS,runtime.GOARCH,s.Current.Protocol,status)
            return nil
        }
        if e!=nil&&!errors.Is(e,Missing){return e}
        if _,e=os.Lstat(path);e==nil{fmt.Fprintln(out,"remote-approval  legacy service  migrate with janus plugin install remote-approval");return nil}
    }
    fmt.Fprintln(out,"remote-approval  not installed  service  janus plugin install remote-approval")
    return nil
}

func installedVersion(path string)(string,error){
    s,err:=state(path)
    if errors.Is(err,Missing){return "",nil}
    if err!=nil{return "",err}
    if !versionPattern.MatchString(s.Current.Version)||!digestPattern.MatchString(s.Current.SHA256){return "",invalid}
    return s.Current.Version,nil
}

func UpgradePlugin()upgrade.Plugin{
    return upgrade.Plugin{Name:"remote-approval",Installed:func()(string,error){
        if runtime.GOOS=="linux"{return installedVersion("/usr/local/libexec/janus-approval")}
        h,err:=localTransportHost();if err!=nil{return "",err}
        return installedVersion(h.binary())
    },Preflight:func(ctx context.Context,next string,data []byte,online bool)error{
        if runtime.GOOS=="linux"{return nil}
        if os.Geteuid()==0{return errors.New("run janus upgrade as the signed-in Mac user")}
        h,err:=localTransportHost();if err!=nil{return err}
        current,err:=state(h.binary());if err!=nil{return err}
        if _,err=verifyWithTicket(ctx,h.binary(),current.Current,online);err!=nil{return err}
        dir,err:=os.MkdirTemp("","janus-approval-check-");if err!=nil{return err}
        defer os.RemoveAll(dir)
        path:=filepath.Join(dir,"janus-approval")
        if err=os.WriteFile(path,data,0700);err!=nil{return err}
        if _,err=verifyWithTicket(ctx,path,release{next,sum(data),api.Protocol,false},online);err!=nil{return errors.New("approval signature or notarization unavailable; verify the download on this Mac while online")}
        return nil
    },Activate:func(cmd *cobra.Command,next string,data []byte)error{
        if len(data)==0||len(data)>maxSize{return invalid}
        return manage(cmd,"upgrade",nil,data,release{next,sum(data),api.Protocol,false})
    },Rollback:func(cmd *cobra.Command)error{
        return Manage(cmd,"rollback",nil)
    }}
}

func Manage(cmd *cobra.Command,action string,guard func()error)error{
    return manage(cmd,action,guard,nil,release{})
}

func manage(cmd *cobra.Command,action string,guard func()error,data []byte,candidate release)error{
    if action=="list"||action=="info"{return describe(cmd)}
    if runtime.GOOS=="darwin"&&os.Geteuid()==0{return errors.New("manage approval as the signed-in Mac user without sudo")}
    if runtime.GOOS=="linux"&&os.Geteuid()!=0{return errors.New("use sudo janus plugin "+action+" remote-approval on Ubuntu")}
    var err error
    online:=data==nil
    if data==nil&&(action=="install"||action=="upgrade"){
        file,_:=cmd.Flags().GetString("file")
        data,candidate,err=fetch(cmd.Context(),file,cmd.ErrOrStderr())
        if err!=nil{return err}
    }
    h,err:=localTransportHost();if err!=nil{return err}
    if action=="install"{
        if err=h.prepare();err!=nil{return err}
    }
    path:=h.binary()
    parent,err:=os.Lstat(filepath.Dir(path))
    if err!=nil||!parent.IsDir()||parent.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid())||parent.Mode().Perm()&0022!=0{return invalid}
    lock,err:=api.TransportLock(h.dir,h.uid,true)
    if err!=nil{return err}
    defer lock.Close()
    s,err:=state(path)
    if err!=nil&&(!errors.Is(err,Missing)||action!="install"){return err}
    old,liveErr:=h.status()
    var original []byte
    if s.Current.Version!=""{
        original,err=verifyWithTicket(cmd.Context(),path,s.Current,online)
        if err!=nil{return err}
        if action=="install"{return errors.New("already installed; use janus plugin upgrade remote-approval")}
        if action=="upgrade"{
            if order,e:=upgrade.Compare(candidate.Version,s.Current.Version);e!=nil||order<0{return errors.New("refusing approval downgrade; use rollback")}
        }
    }else if action=="install"{
        original,err=regular(path,true)
        if err!=nil&&!os.IsNotExist(err){return err}
        if runtime.GOOS=="linux"&&len(original)>0{return errors.New("use the Ubuntu approval migration script before installing the plugin")}
        if len(original)>0&&(liveErr!=nil||old.Protocol!=0){return errors.New("unmanaged executable: verify the existing service before migration")}
    }else{return Missing}
    if action=="remove"{
        if guard==nil{return errors.New("cannot verify approval dependencies")}
        if runtime.GOOS=="darwin"{
            if err=guard();err!=nil{return err}
        }else if exec.Command("/usr/bin/systemctl","is-active","--quiet","janus-approval.socket").Run()==nil||
            exec.Command("/usr/bin/systemctl","is-enabled","--quiet","janus-approval.socket").Run()==nil{
            return errors.New("the Ubuntu session service requires approval; retire its socket and Core service first")
        }else if data,e:=os.ReadFile("/etc/systemd/system/janus-ssh.service.d/devices.conf");e!=nil&&!os.IsNotExist(e)||bytes.Contains(data,[]byte("LoadCredential=trusted-phone:")){
            return errors.New("check Janus SSH phone approval dependencies before removing remote-approval")
        }
        if err=h.stop();err!=nil{return err}
        if err=os.Remove(path);err!=nil{return err}
        if err=os.Remove(path+".plugin");err!=nil{return err}
        for _,ext:=range []string{".previous",".legacy"}{if err=os.Remove(path+ext);err!=nil&&!os.IsNotExist(err){return err}}
        fmt.Fprintln(cmd.OutOrStdout(),"remote-approval plugin removed. Pairing and transport settings retained.")
        return nil
    }
    if action=="rollback"{
        candidate=s.Previous
        if candidate.Version==""{return errors.New("no previous compatible remote-approval plugin")}
        data,err=verify(cmd.Context(),path+".previous",candidate)
        if err!=nil{return err}
    }
    if len(data)==0||sum(data)!=candidate.SHA256{return invalid}
    mode:=os.FileMode(0700)
    if runtime.GOOS=="linux"{mode=0755}
    staged:=path+".staged"
    if err=atomic(staged,data,mode);err!=nil{return err}
    defer os.Remove(staged)
    if _,err=verifyWithTicket(cmd.Context(),staged,candidate,online);err!=nil{return err}
    if err=handshake(cmd.Context(),staged,candidate);err!=nil{return err}
    if original!=nil&&s.Current.Version==""{
        if err=atomic(path+".legacy",original,mode);err!=nil{return err}
    }
    prev,prevErr:=regular(path+".previous",true)
    if prevErr!=nil&&!os.IsNotExist(prevErr){return prevErr}
    if err=os.Rename(staged,path);err!=nil{return err}
    activate:=func()error{
        if liveErr==nil{
            if e:=h.restart(old.PID,old.Policy,old.Saved);e!=nil{return e}
        }else if e:=h.start();e!=nil{return e}
        next,e:=h.status()
        if e!=nil||next.Protocol!=api.Protocol||next.Version!=candidate.Version{return invalid}
        if liveErr==nil&&(next.PrivateEndpoint!=old.PrivateEndpoint||next.PrivateListen!=old.PrivateListen||
            next.PairingRequired!=old.PairingRequired||next.RelayNode!=old.RelayNode){return errors.New("approval identity or addresses changed")}
        if s.Current.Version!=""{
            if e=atomic(path+".previous",original,mode);e!=nil{return e}
        }
        index,_:=json.Marshal(installation{candidate,s.Current})
        return atomic(path+".plugin",index,mode&0666)
    }
    if err=activate();err!=nil{
        if original==nil{
            _=h.stop()
            _=os.Remove(path)
        }else{
            if e:=atomic(path,original,mode);e!=nil{return fmt.Errorf("%w; restore executable manually",err)}
            if prev!=nil{if e:=atomic(path+".previous",prev,mode);e!=nil{return fmt.Errorf("%w; verify rollback bundle",err)}}
            if liveErr==nil&&h.restart(0,old.Policy,old.Saved)!=nil{return fmt.Errorf("%w; verify service recovery",err)}
        }
        return err
    }
    fmt.Fprintln(cmd.OutOrStdout(),"remote-approval service active. Protocol",api.Protocol,"version",candidate.Version)
    return nil
}

func(h transportHost)label()string{return "gui/"+strconv.Itoa(int(h.uid))+"/com.janus.ai.approval.dev.agent"}
