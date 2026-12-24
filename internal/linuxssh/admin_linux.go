package linuxssh

import (
    "bufio"
    "bytes"
    "context"
    "crypto/rand"
    "crypto/subtle"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "time"

    assets "github.com/leo1394/homebrew-janus/deploy/ssh"
    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
    "golang.org/x/sys/unix"
    "golang.org/x/term"
)

const (
    program="/usr/local/bin/janus"
    directory="/etc/janus-ssh"
    config=directory+"/devices.json"
    vault="/etc/credstore.encrypted"
    units="/etc/systemd/system/"
    dropin=units+"janus-ssh.service.d/devices.conf"
    policy="/usr/share/polkit-1/actions/com.janus.ssh.policy"
)

func command(path string,args ...string)*exec.Cmd{
    c:=exec.Command(path,args...)
    c.Env=[]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin","HOME=/","LANG=C.UTF-8"}
    c.Dir="/"
    return c
}

func system(args ...string)error{
    c:=command("/usr/bin/systemctl",args...)
    if c.Run()!=nil{return fmt.Errorf("could not %s Janus; check the installation and retry",args[0])}
    return nil
}

func account(name string)(*syscall.Credential,error){
    u,err:=user.Lookup(name)
    if _,ok:=err.(user.UnknownUserError);ok{
        if command("/usr/sbin/useradd","--system","--user-group","--no-create-home","--shell","/usr/sbin/nologin",name).Run()!=nil{return nil,errors.New("cannot create Janus service account")}
        u,err=user.Lookup(name)
    }
    if err!=nil{return nil,err}
    uid,e1:=strconv.ParseUint(u.Uid,10,32)
    gid,e2:=strconv.ParseUint(u.Gid,10,32)
    if e1!=nil||e2!=nil||uid==0||gid==0||uid>=1000{return nil,errors.New("unsafe Janus service identity")}
    return &syscall.Credential{Uid:uint32(uid),Gid:uint32(gid)},nil
}

func secureDir(path string,mode os.FileMode)error{
    if path=="/"{return nil}
    if err:=secureDir(filepath.Dir(path),0755);err!=nil{return err}
    if err:=os.Mkdir(path,mode);err!=nil&&!os.IsExist(err){return err}
    st,err:=os.Lstat(path)
    if err!=nil||!st.IsDir()||st.Sys().(*syscall.Stat_t).Uid!=0||st.Mode().Perm()&0022!=0{return fmt.Errorf("unsafe Janus installation directory: %s",path)}
    return nil
}

func lock(path string)(*os.File,error){
    f,err:=os.OpenFile(path,os.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC,0)
    if err!=nil{return nil,err}
    if unix.Flock(int(f.Fd()),unix.LOCK_EX|unix.LOCK_NB)!=nil{
        f.Close()
        return nil,errors.New("Janus SSH is busy; finish active sessions and retry")
    }
    return f,nil
}

func load()(registry,error){
    var r registry
    current,err:=snapshot(config)
    if err!=nil{return r,err}
    if current.data==nil{
        r.Host,err=os.Hostname()
        return r,err
    }
    dec:=json.NewDecoder(bytes.NewReader(current.data))
    dec.DisallowUnknownFields()
    if dec.Decode(&r)!=nil||dec.Decode(new(any))!=io.EOF||r.Host==""{return r,errors.New("invalid Janus SSH configuration; previous data retained")}
    _,_,_,err=r.settings()
    return r,err
}

func activate()error{
    if err:=system("daemon-reload");err!=nil{return err}
    if err:=system("enable","--now","janus-ssh.socket");err!=nil{return err}
    if err:=system("restart","janus-ssh.service");err!=nil{return err}
    // A successful exec is insufficient. Verify that the broker can read its credentials.
    return cm.Ready(context.Background())
}

func save(r registry,changes []change)error{
    data,unit,xml,err:=r.settings()
    if err!=nil{return err}
    busy,err:=lock(directory+"/sessions");if err!=nil{return err};defer busy.Close()
    changes=append(changes,change{config,data,0600},change{dropin,[]byte(unit),0600},
        change{units+"janus-ssh.service",assets.Service,0644},change{units+"janus-ssh.socket",assets.Socket,0644})
    if strings.Contains(xml,"<action "){
        if _,e:=os.Stat("/usr/bin/pkcheck");e!=nil{return errors.New("desktop authorization unavailable; enable desktop authentication or select phone approval")}
        if err=secureDir(filepath.Dir(policy),0755);err!=nil{return err}
        changes=append(changes,change{policy,[]byte(xml),0644})
    }else if _,e:=os.Lstat(policy);e==nil{changes=append(changes,change{path:policy})}
    return apply(changes,activate,func()error{
        if _,e:=os.Stat(config);os.IsNotExist(e){
            _=system("disable","--now","janus-ssh.socket")
            return system("daemon-reload")
        }
        return activate()
    })
}

func confirm(prompt string)error{
    fmt.Fprintf(os.Stderr,"%s [y/N] ",prompt)
    answer,err:=bufio.NewReader(os.Stdin).ReadString('\n')
    if err!=nil||!strings.EqualFold(strings.TrimSpace(answer),"y"){return errors.New("cancelled; SSH credentials unchanged")}
    return nil
}

func encrypt(name string,b []byte)([]byte,error){
    c:=command("/usr/bin/systemd-creds","encrypt","--name="+name,"-","-")
    c.Stdin=bytes.NewReader(b)
    sealed,err:=c.Output()
    if err!=nil||len(sealed)==0{return nil,errors.New("Janus could not protect the credential; nothing saved")}
    return sealed,nil
}

func probe(d cm.Device,secret []byte,worker *syscall.Credential)(string,error){
    c:=command(program,"__ssh-check",d.User,d.Host,strconv.Itoa(d.Port),d.Fingerprint)
    c.Stdin=bytes.NewReader(secret)
    c.SysProcAttr=&syscall.SysProcAttr{Credential:worker}
    pin,err:=c.Output()
    if err!=nil||len(pin)==0{return "",errors.New("SSH verification failed; check the server, fingerprint and password. Previous credentials retained")}
    return string(pin),nil
}

// Run the optional desktop dialog as the invoking user. Never send root
// through a user-controlled display server or inherit the caller's environment.
func passwordPrompt(d cm.Device,input,display,prompt string,seconds int)([]byte,error){
    timeout:="--timeout="+strconv.Itoa(seconds)
    var ask *exec.Cmd
    switch input{
    case "tty":
        ask=command("/usr/bin/systemd-ask-password","-n","--echo=no",timeout,prompt)
        ask.Stdin,ask.Stderr=os.Stdin,os.Stderr
    case "gui":
        number,ok:=strings.CutPrefix(display,"wayland-")
        if !ok||len(number)==0||len(number)>5||strings.Trim(number,"0123456789")!=""{return nil,errors.New("invalid desktop session")}
        uid:=strconv.FormatUint(uint64(d.UID),10)
        u,err:=user.LookupId(uid);if err!=nil{return nil,err}
        gid,err:=strconv.ParseUint(u.Gid,10,32);if err!=nil||gid==0||d.UID==0{return nil,os.ErrPermission}
        ask=command("/usr/bin/zenity","--password","--title="+prompt,timeout)
        ask.Env=append(ask.Env,"HOME="+u.HomeDir,"GDK_BACKEND=wayland","XDG_RUNTIME_DIR=/run/user/"+uid,"WAYLAND_DISPLAY="+display)
        ask.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:d.UID,Gid:uint32(gid)}}
    default:return nil,errors.New("invalid password input mode")
    }
    secret,err:=ask.Output()
    if input=="gui"{secret=bytes.TrimSuffix(secret,[]byte{'\n'})}
    if err!=nil||len(secret)==0||len(secret)>4096||bytes.IndexAny(secret,"\x00\r\n")>=0{
        clear(secret)
        return nil,errors.New("password entry unavailable, cancelled or invalid; retry from a private terminal with --input tty")
    }
    return secret,nil
}

func candidate(d cm.Device,worker *syscall.Credential,input,display string)([]byte,error){
    deadline:=time.Now().Add(180*time.Second)
    secret,err:=passwordPrompt(d,input,display,"Janus SSH password for "+d.Address(),180)
    if err!=nil{return nil,err}
    defer clear(secret)
    seconds:=int(time.Until(deadline)/time.Second)
    if seconds<1{return nil,errors.New("password entry timed out")}
    repeat,err:=passwordPrompt(d,input,display,"Confirm Janus SSH password for "+d.Address(),seconds)
    if err!=nil{return nil,err}
    defer clear(repeat)
    if subtle.ConstantTimeCompare(secret,repeat)!=1{return nil,errors.New("passwords did not match; nothing saved")}
    if _,err=probe(d,secret,worker);err!=nil{return nil,err}
    return encrypt("ssh-"+d.ID,secret)
}

func admin(args []string)error{
    if os.Geteuid()!=0||len(args)==0{return os.ErrPermission}
    self,e:=os.Executable()
    if e!=nil||self!=program{return errors.New("install Janus before managing SSH")}
    for _,tool:=range []string{"/usr/bin/systemctl","/usr/bin/systemd-creds","/usr/bin/systemd-ask-password","/run/systemd/system"}{
        if _,err:=os.Stat(tool);err!=nil{return errors.New("this host lacks required Ubuntu services; use Ubuntu 24.04 or later with system services running")}
    }
    for _,path:=range []string{directory,filepath.Dir(dropin),vault}{
        mode:=os.FileMode(0755);if path==vault{mode=0700}
        if err:=secureDir(path,mode);err!=nil{return err}
    }
    if err:=os.Chmod(directory,0755);err!=nil{return err}
    guard,err:=lock(directory);if err!=nil{return err};defer guard.Close()
    service,err:=account("janus-ssh");if err!=nil{return err}
    f,err:=os.OpenFile(directory+"/sessions",os.O_RDONLY|os.O_CREATE|unix.O_NOFOLLOW,0640)
    if err!=nil{return err}
    err=f.Chown(0,int(service.Gid))
    if err==nil{err=f.Chmod(0640)}
    f.Close();if err!=nil{return err}
    r,err:=load();if err!=nil{return err}
    op:=args[0]
    if op=="setup"&&len(args)==1{return save(r,nil)}
    if len(args)!=7||!term.IsTerminal(0)||!term.IsTerminal(2){return errors.New("open a private interactive terminal to manage SSH")}
    uid,err:=strconv.ParseUint(os.Getenv("SUDO_UID"),10,32)
    if err!=nil||uid==0||uint32(uid)==service.Uid{return errors.New("run janus as the device owner; Janus will request administrator authorization")}
    port,err:=strconv.Atoi(args[3]);if err!=nil{return err}
    endpoint:=cm.Endpoint{User:args[1],Host:args[2],Port:port}
    index,err:=r.find(endpoint,uint32(uid));if err!=nil{return err}
    var d cm.Device
    if index<0{
        if op=="remove"{return nil}
        if op!="add"{return errors.New("register this target with janus spawn first")}
        var token [12]byte
        rand.Read(token[:])
        d=cm.Device{Endpoint:endpoint,UID:uint32(uid),ID:"ssh-"+hex.EncodeToString(token[:]),Mode:args[4],Revision:"1"}
        if !cm.ValidEndpoint(endpoint){return errors.New("invalid SSH address")}
    }else{
        d=r.Devices[index]
        if op=="add"{return errors.New("target already registered")}
        if op=="policy"{d.Mode=args[4]}
    }
    if op!="add"&&op!="rotate"&&op!="remove"&&op!="policy"{return os.ErrPermission}
    if d.Mode!="local"&&d.Mode!="remote"&&d.Mode!="either"&&d.Mode!="both"{return errors.New("choose local, remote, either or both")}
    if op=="add"||op=="rotate"{
        worker,e:=account("janus-ssh-check");if e!=nil{return e}
        if worker.Uid==service.Uid||worker.Uid==uint32(uid){return os.ErrPermission}
        if op=="add"{
            d.Fingerprint,err=probe(d,nil,worker);if err!=nil{return err}
            fmt.Fprintln(os.Stderr,"Check the server fingerprint independently before accepting.")
        }
        if err=confirm(fmt.Sprintf("Janus %s %s for UID %d · %s · %s?",op,d.Address(),uid,d.Mode,d.Fingerprint));err!=nil{return err}
        if op=="add"&&d.Mode!="local"{if err=phone(&r,uint32(uid));err!=nil{return err}}
        if err=r.update(op,d);err!=nil{return err}
        sealed,e:=candidate(d,worker,args[5],args[6]);if e!=nil{return e}
        return save(r,[]change{{vault+"/janus-ssh-"+d.ID+".cred",sealed,0600}})
    }
    if err=confirm(fmt.Sprintf("Janus %s %s for UID %d · %s?",op,d.Address(),uid,d.Mode));err!=nil{return err}
    if op=="policy"&&d.Mode!="local"{if err=phone(&r,uint32(uid));err!=nil{return err}}
    if err=r.update(op,d);err!=nil{return err}
    var changes []change
    if op=="remove"{changes=append(changes,change{path:vault+"/janus-ssh-"+d.ID+".cred"})}
    return save(r,changes)
}

func worker(args []string)error{
    if len(args)!=4||os.Getuid()==0{return os.ErrPermission}
    port,err:=strconv.Atoi(args[2]);if err!=nil{return err}
    b,err:=io.ReadAll(io.LimitReader(os.Stdin,4097));defer clear(b)
    if err!=nil||len(b)>4096{return os.ErrInvalid}
    ctx,cancel:=context.WithTimeout(context.Background(),35*time.Second);defer cancel()
    pin,err:=check(ctx,cm.Endpoint{User:args[0],Host:args[1],Port:port},args[3],b)
    if err==nil{_,err=fmt.Print(pin)}
    return err
}
