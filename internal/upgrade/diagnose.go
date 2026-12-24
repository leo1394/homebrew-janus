package upgrade

import (
    "fmt"
    "io"
    "os"
    "runtime"

    "github.com/spf13/cobra"
)

func diagnoseEnvironment(out io.Writer){
    configured:=false
    for _,name:=range []string{"https_proxy","HTTPS_PROXY","all_proxy","ALL_PROXY"}{
        if os.Getenv(name)!=""{configured=true}
    }
    fmt.Fprintf(out,"Platform %s/%s, proxy configured=%t, proxy exclusions configured=%t\n",runtime.GOOS,runtime.GOARCH,configured,os.Getenv("no_proxy")!=""||os.Getenv("NO_PROXY")!="")
    if runtime.GOOS=="linux"&&os.Geteuid()==0{fmt.Fprintln(out,"Running as root. Run janus upgrade as your regular user to use your network settings.")}
    fmt.Fprintln(out,"Checking api.github.com and the GitHub release download path...")
}

func diagnoseRelease(cmd *cobra.Command,d dependencies,next string)error{
    fmt.Fprintf(cmd.OutOrStdout(),"Latest stable v%s, installed v%s\n",next,d.version)
    base:=releaseBase(next)
    sums,err:=d.fetch(cmd.Context(),base+"SHA256SUMS");if err!=nil{return fmt.Errorf("release checksum download: %w",err)}
    if _,err=checksum(sums,coreName(next));err!=nil{return err}
    fmt.Fprintln(cmd.OutOrStdout(),"Release checksums reachable. Found",coreName(next))
    if err=d.probe(cmd.Context(),base+coreName(next));err!=nil{return err}
    fmt.Fprintln(cmd.OutOrStdout(),"Archive redirect and response headers reachable.")
    if order,e:=Compare(next,"0.6.1");e==nil&&order<=0{
        fmt.Fprintln(cmd.OutOrStdout(),"This release predates signed offline packages.")
        return nil
    }
    sig,err:=d.fetch(cmd.Context(),base+"SHA256SUMS.sig");if err!=nil{return fmt.Errorf("release signature download: %w",err)}
    if err=d.verify(next,sums,sig);err!=nil{return err}
    fmt.Fprintln(cmd.OutOrStdout(),"Release signature verified.")
    return nil
}
