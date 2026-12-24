//go:build linux || darwin

package upgrade

import (
    "context"
    "debug/elf"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "runtime"
    "strconv"
    "syscall"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

const ubuntuCore="/usr/local/libexec/janus-approval-core"

// The Ubuntu archive also contains a first-time migration script. Never run it
// during an upgrade or replace the admin's units, credentials or configuration.
func ubuntuTarget(path string)(target,error){
    if path!=ubuntuCLI{return target{},errors.New("unsupported Ubuntu installation; expected provisioned /usr/local/bin/janus")}
    if os.Geteuid()!=0{return target{},errors.New("Ubuntu installation requires administrator authorization")}
    paths:=[]string{"/usr","/usr/local","/usr/local/bin","/usr/local/libexec",ubuntuCLI}
    if _,e:=os.Lstat(ubuntuCore);!os.IsNotExist(e){
        paths=append(paths,ubuntuCore,"/etc/systemd/system/janus-approval-core.service","/etc/systemd/system/janus-approval.socket")
    }else{
        paths=append(paths,"/etc/janus-ssh/devices.json","/etc/systemd/system/janus-ssh.service","/etc/systemd/system/janus-ssh.socket")
    }
    for _,p:=range paths{
        st,err:=os.Lstat(p)
        if err!=nil{return target{},fmt.Errorf("check provisioned Ubuntu installation: %w",err)}
        dir:=p=="/usr"||p=="/usr/local"||p=="/usr/local/bin"||p=="/usr/local/libexec"
        if st.Sys().(*syscall.Stat_t).Uid!=0||st.Mode().Perm()&0022!=0||dir&&!st.IsDir()||!dir&&!st.Mode().IsRegular(){
            return target{},fmt.Errorf("unsafe Ubuntu installation path: %s",p)
        }
    }
    return target{ubuntu:true},nil
}

func installUbuntu(ctx context.Context,payload,next string,finish func()error)error{
    // Share the initial installer's directory lock even while the service
    // transport lock is released for the target CLI's plugin transaction.
    guard,err:=os.OpenFile("/usr/local/libexec",os.O_RDONLY|syscall.O_NOFOLLOW,0)
    if err!=nil{return err}
    defer guard.Close()
    if err=syscall.Flock(int(guard.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{return errors.New("another Janus host installation is active")}
    paths:=[]string{ubuntuCLI}
    _,coreErr:=os.Stat(ubuntuCore)
    if coreErr==nil{paths=append(paths,ubuntuCore)}
    const bundle="/usr/local/libexec/janus-approval.bundle"
    if _,e:=os.Stat(bundle);e==nil{
        if err:=os.Link(filepath.Join(payload,"janus-approval"),filepath.Join(payload,"janus-approval.bundle"));err!=nil{return err}
        paths=append(paths,bundle)
    }
    for _,name:=range []string{"janus","janus-approval-core"}{
        f,err:=elf.Open(filepath.Join(payload,name));if err!=nil{return err}
        f.Close()
        if f.Type!=elf.ET_EXEC||f.Machine!=map[string]elf.Machine{"amd64":elf.EM_X86_64,"arm64":elf.EM_AARCH64}[runtime.GOARCH]{return errors.New("invalid Ubuntu release architecture")}
    }
    releaseLock:=func(){}
    if _,e:=os.Stat("/var/lib/janus-approval");coreErr==nil||!os.IsNotExist(e){
        account,err:=user.Lookup("janus-approval");if err!=nil{return err}
        uid,err:=strconv.ParseUint(account.Uid,10,32);if err!=nil||uid==0{return errors.New("invalid Ubuntu approval account")}
        lock,err:=api.TransportLock("/var/lib/janus-approval",uint32(uid),true)
        if err!=nil{return err}
        releaseLock=func(){if lock!=nil{lock.Close();lock=nil}}
        defer releaseLock()
    }
    if _,err:=ubuntuTarget(ubuntuCLI);err!=nil{return err}
    running,err:=os.Stat("/proc/self/exe");if err!=nil{return err}
    current,err:=os.Stat(ubuntuCLI)
    if err!=nil||!os.SameFile(running,current){return errors.New("CLI changed during upgrade; rerun janus upgrade")}
    restart:=func(ctx context.Context)error{
        ctx,cancel:=context.WithTimeout(ctx,45*time.Second);defer cancel()
        if coreErr==nil{
            if err:=exec.CommandContext(ctx,"/usr/bin/systemctl","try-restart","janus-approval-core.service").Run();err!=nil{return err}
        }
        return exec.CommandContext(ctx,ubuntuCLI,"__ssh-admin","setup").Run()
    }
    return replaceHost(payload,paths,func()error{
        check,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
        data,err:=exec.CommandContext(check,ubuntuCLI,"version").Output();if err!=nil{return err}
        if err=verifyVersionOutput(string(data),next);err!=nil{return err}
        if err:=restart(ctx);err!=nil{return err}
        if coreErr==nil{
            health,done:=context.WithTimeout(ctx,15*time.Second);defer done()
            if err:=exec.CommandContext(health,"/usr/bin/systemctl","is-active","--quiet","janus-approval.socket").Run();err!=nil{return errors.New("approval socket failed health check")}
        }
        // The service plugin acquires its own transport lock. Keep the host
        // backups until both its handshake and service validation succeed.
        releaseLock()
        return finish()
    },func()error{return restart(context.Background())})
}

// Stage each replacement on its destination filesystem. Retain links to the
// original inodes until version verification and service activation succeed.
func replaceHost(payload string,paths []string,activate,recoverService func()error)error{
    type file struct{path,old,next string}
    var files []file
    preserve:=map[string]bool{}
    for _,path:=range paths{
        dir,err:=os.MkdirTemp(filepath.Dir(path),".janus-upgrade-");if err!=nil{return err}
        candidate:=file{path,filepath.Join(dir,"old"),filepath.Join(dir,"new")}
        defer os.Remove(dir)
        defer os.Remove(candidate.next)
        if err=os.Link(path,candidate.old);err!=nil{return err}
        defer func(){if !preserve[candidate.old]{os.Remove(candidate.old)}}()
        files=append(files,candidate)
        if err=stageHostBinary(filepath.Join(payload,filepath.Base(path)),candidate.next);err!=nil{return err}
    }
    var err error
    changed:=0
    for _,f:=range files{
        if err=os.Rename(f.next,f.path);err!=nil{break}
        changed++
    }
    if err==nil{err=activate()}
    if err!=nil{
        for i:=changed-1;i>=0;i--{
            f:=files[i]
            if e:=os.Rename(f.old,f.path);e!=nil{preserve[f.old]=true;err=errors.Join(err,fmt.Errorf("restore %s from %s: %w",f.path,f.old,e))}
        }
        if changed==len(files){
            if e:=recoverService();e!=nil{err=errors.Join(err,fmt.Errorf("check janus-approval-core.service recovery: %w",e))}
        }
        return fmt.Errorf("Ubuntu Core upgrade failed: %w",err)
    }
    return nil
}

func stageHostBinary(source,destination string)error{
    input,err:=os.Open(source);if err!=nil{return err}
    defer input.Close()
    output,err:=os.OpenFile(destination,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0700);if err!=nil{return err}
    if _,err=io.Copy(output,input);err==nil{err=output.Chmod(0755)}
    if err==nil{err=output.Sync()}
    if e:=output.Close();err==nil{err=e}
    return err
}
