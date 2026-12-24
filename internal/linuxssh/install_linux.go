package linuxssh

import (
    "crypto/sha256"
    "errors"
    "fmt"
    "os"
    "strings"
    "syscall"

    plugin "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
)

func install()error{
    if os.Geteuid()!=0{return os.ErrPermission}
    syscall.Umask(0022)
    for _,dir:=range []string{"/usr/local/bin","/usr/local/libexec"}{
        if err:=secureDir(dir,0755);err!=nil{return err}
    }
    guard,err:=lock("/usr/local/libexec");if err!=nil{return err};defer guard.Close()
    self,err:=os.ReadFile("/proc/self/exe");if err!=nil{return err}
    transport,err:=os.ReadFile("janus-approval")
    if err!=nil||fmt.Sprintf("%x",sha256.Sum256(transport))!=plugin.OfflineSHA256{return errors.New("phone component does not match this Janus release")}
    if st,e:=os.Lstat(program);e==nil{
        if !st.Mode().IsRegular()||st.Sys().(*syscall.Stat_t).Uid!=0||st.Mode().Perm()&0022!=0{return errors.New("unsafe existing Janus installation")}
        out,e:=command(program,"version").Output()
        fields:=strings.Fields(string(out))
        if e!=nil||len(fields)<5||!strings.HasPrefix(string(out),metadata.DisplayName+" version "){return errors.New("unrecognized existing Janus installation")}
        current:=strings.Fields(strings.TrimPrefix(string(out),metadata.DisplayName+" version "))[0]
        if order,e:=upgrade.Compare(metadata.Version,current);e!=nil||order<0{return errors.New("refusing to downgrade Janus")}
    }
    err=apply([]change{{bundled,transport,0644},{program,self,0755}},func()error{
        c:=command(program,"__ssh-admin","setup")
        c.Stderr=os.Stderr
        return c.Run()
    },func()error{return nil})
    if err==nil{fmt.Println("Janus is ready. Register an SSH device with janus spawn USER@HOST [-p PORT].")}
    return err
}
