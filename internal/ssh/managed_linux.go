package ssh

import (
    "context"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "strconv"
    "strings"

    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/selector"
    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func(r *Runtime)ManagedTerminal(ctx context.Context,p janus.Profile,local,fresh bool)error{
    in,ok:=r.In.(*os.File)
    if !ok||r.CredentialNamespace!=""||p.IsAgent(){return errors.New("unsupported Linux SSH session")}
    var register func()error
    if fresh{register=func()error{_,err:=r.Store.RegisterAuthenticatedSSH(ctx,p);return err}}
    return cm.Attach(ctx,cm.Endpoint{User:p.User,Host:p.Host,Port:p.Port},local,in,r.Out,r.Err,register)
}

func(r *Runtime)ManagedPolicy(ctx context.Context,p janus.Profile)(string,error){
    return cm.Inspect(ctx,cm.Endpoint{User:p.User,Host:p.Host,Port:p.Port})
}

func(r *Runtime)ManageSSH(ctx context.Context,p janus.Profile,op,mode string)error{
    f,ok:=r.In.(*os.File)
    if !ok||!term.IsTerminal(int(f.Fd()))||os.Getuid()==0||p.DevicePlatform()!="terminal"||p.DeviceType()!="ssh"||r.CredentialNamespace!=""{
        return errors.New("manage SSH devices in a private terminal as the signed-in account")
    }
    if !cm.ValidEndpoint(cm.Endpoint{User:p.User,Host:p.Host,Port:p.Port}){return errors.New("invalid SSH endpoint")}
    input,display:="",""
    if op=="add"||op=="rotate"{
        input=credentialinput.Mode(ctx)
        if input==credentialinput.Unavailable{return credentialinput.ErrUnavailable}
        if input==credentialinput.GUI{
            display=os.Getenv("WAYLAND_DISPLAY")
            if _,err:=os.Stat("/usr/bin/zenity");err!=nil||display==""||os.Getenv("SSH_CONNECTION")!=""||os.Getenv("SSH_TTY")!=""{
                return errors.New("GUI password entry requires a local Ubuntu Wayland desktop with Zenity; use --input tty in a private terminal")
            }
        }
    }
    if op=="add"&&mode==""{
        choices:=[]selector.Candidate{{Name:"Phone approval",Path:"remote"},{Name:"Desktop authentication",Path:"local"},{Name:"Desktop and phone",Path:"both"},{Name:"Phone or desktop",Path:"either"}}
        if os.Getenv("SSH_CONNECTION")==""&&(os.Getenv("DISPLAY")!=""||os.Getenv("WAYLAND_DISPLAY")!=""){choices[0],choices[1]=choices[1],choices[0]}
        picked,ok,e:=selector.SelectOne(ctx,f,r.Err,selector.Prompt{Title:"Choose how to approve SSH connections"},choices)
        if e!=nil{return e}
        if !ok{return errors.New("SSH registration cancelled")}
        mode=picked.Path
    }
    fmt.Fprintln(r.Err,"Janus needs administrator authorization to update SSH credentials.")
    c:=exec.CommandContext(ctx,"/usr/bin/sudo","-k","--","/usr/local/bin/janus","__ssh-admin",op,p.User,p.Host,strconv.Itoa(p.Port),mode,input,display)
    c.Stdin,c.Stdout,c.Stderr=f,r.Out,r.Err
    if err:=c.Run();err!=nil{return errors.New("Janus SSH change did not complete; check the message above")}
    return nil
}

// Only exact endpoints are supported. Do not resolve user
// SSH config, ProxyCommand, forwarding, or remote commands in the broker.
func(r *Runtime)ManagedSpawn(ctx context.Context,args []string,local bool)error{
    args=normalize(args)
    port:=22
    usage:=errors.New("SSH registration: janus spawn USER@HOST [-p PORT]")
    if len(args)==3&&args[0]=="-p"{
        var err error
        port,err=strconv.Atoi(args[1]);if err!=nil{return usage}
        args=args[2:]
    }
    if len(args)!=1{return usage}
    user,host,ok:=strings.Cut(args[0],"@")
    if !ok||user==""||host==""{return usage}
    p,fresh,err:=r.Store.PrepareSSH(user,host,port)
    if err!=nil{return err}
    mode,err:=r.ManagedPolicy(ctx,p);if err!=nil{return err}
    if mode==""{
        if local{mode="local"}
        if err=r.ManageSSH(ctx,p,"add",mode);err!=nil{return err}
        // The administrator worker has verified the candidate login. Keep the
        // device manageable even if the first terminal approval is cancelled.
        if fresh{
            if _,err=r.Store.RegisterAuthenticatedSSH(ctx,p);err!=nil{return err}
            fresh=false
        }
        local=false
    }else if mode=="local"{local=false}
    return r.ManagedTerminal(ctx,p,local,fresh)
}
