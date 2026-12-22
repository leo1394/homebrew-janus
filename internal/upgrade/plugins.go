package upgrade

import (
    "context"
    "errors"
    "fmt"
    "io"
    "os/exec"

    "github.com/spf13/cobra"
)

// Installed returns an empty version only when there is no managed installation.
// Prepare checks the confirmed release and warms the verified download cache.
type Plugin struct{
    Name string
    Installed func()(string,error)
    Prepare func(context.Context,[]byte,string,io.Writer)error
}

type pending struct{
    Plugin
    current string
}

func pendingPlugins(plugins []Plugin,next string)([]pending,error){
    var plan []pending
    for _,p:=range plugins{
        current,err:=p.Installed()
        if err!=nil{return nil,fmt.Errorf("inspect %s: %w",p.Name,err)}
        if current==""{continue}
        order,err:=Compare(current,next)
        if err!=nil{return nil,fmt.Errorf("inspect %s: %w",p.Name,err)}
        if order>0{return nil,fmt.Errorf("%s v%s is newer than target v%s; refusing downgrade",p.Name,current,next)}
        if order<0{plan=append(plan,pending{p,current})}
    }
    return plan,nil
}

// Only the verified target executable knows its plugin protocol and release tag.
// Never resolve janus through PATH or turn a concurrent removal into an install.
func syncPlugins(cmd *cobra.Command,d dependencies,executable string,plan []pending,next string)error{
    var failures []error
    for _,p:=range plan{
        if err:=cmd.Context().Err();err!=nil{failures=append(failures,err);break}
        child:=exec.CommandContext(cmd.Context(),executable,"plugin","upgrade",p.Name)
        child.Stdout=cmd.OutOrStdout()
        child.Stderr=cmd.ErrOrStderr()
        err:=d.run(child)
        if err==nil{
            var version string
            version,err=p.Installed()
            if err==nil&&version!=next{err=errors.New("installed plugin does not match target version")}
        }
        if err!=nil{failures=append(failures,fmt.Errorf("%s: %w",p.Name,err));continue}
        fmt.Fprintf(cmd.OutOrStdout(),"Updated %s to v%s.\n",p.Name,next)
    }
    if err:=errors.Join(failures...);err!=nil{
        return fmt.Errorf("Janus Core is at v%s; plugin upgrade incomplete: %w; rerun 'janus upgrade' to finish",next,err)
    }
    return nil
}
