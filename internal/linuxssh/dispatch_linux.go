package linuxssh

import (
    "errors"
    "os"
    "os/exec"

    "golang.org/x/term"
)

func Dispatch(args []string)(bool,error){
    if len(args)==0{return false,nil}
    switch args[0]{
    case "__ssh-install":return true,install()
    case "__ssh-admin":return true,admin(args[1:])
    case "__ssh-check":return true,worker(args[1:])
    case "__ssh-serve":Serve();return true,nil
    case "__ssh-pair":return true,pairWorker(args[1:])
    case "approval":
        if len(args)<2||args[1]!="pair"{return false,nil}
        if _,e:=os.Stat(directory+"/phone-owner");e!=nil{return false,nil}
        for _,flag:=range args[2:]{if flag!="--inline"&&flag!="--inline=false"&&flag!="--manual"{return false,nil}}
        if os.Geteuid()==0{
            if err:=renewPhone();err!=nil{return true,err}
            return false,nil
        }
        if !term.IsTerminal(0){return true,errors.New("open a private terminal for pairing")}
        cmd:=exec.Command("/usr/bin/sudo",append([]string{"-k","--",program},args...)...)
        cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
        return true,cmd.Run()
    case "upgrade":
        if os.Geteuid()!=0&&(len(args)==1||len(args)==2&&args[1]=="--yes"){
            if self,e:=os.Executable();e!=nil||self!=program{return false,nil}
            if !term.IsTerminal(0){return true,errors.New("run janus upgrade in an administrator terminal")}
            cmd:=exec.Command("/usr/bin/sudo",append([]string{"--",program},args...)...)
            cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
            return true,cmd.Run()
        }
    }
    return false,nil
}
