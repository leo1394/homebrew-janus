package upgrade

import (
    "context"
    "errors"
    "fmt"
    "os/exec"

    "github.com/spf13/cobra"
)

// Activate is called by the target Core with an authenticated, in-memory asset.
type Plugin struct{
    Name string
    Installed func()(string,error)
    Preflight func(context.Context,string,[]byte,bool)error
    Activate func(*cobra.Command,string,[]byte)error
    Rollback func(*cobra.Command)error
}

type pending struct{
    Plugin
    current string
}

func pendingPlugins(plugins []Plugin,next string,includeCurrent bool)([]pending,error){
    var plan []pending
    for _,p:=range plugins{
        current,err:=p.Installed()
        if err!=nil{return nil,fmt.Errorf("inspect %s: %w",p.Name,err)}
        if current==""{continue}
        order,err:=Compare(current,next);if err!=nil{return nil,err}
        if order>0{return nil,fmt.Errorf("%s v%s is newer than target v%s; refusing downgrade",p.Name,current,next)}
        if order<0||includeCurrent{plan=append(plan,pending{p,current})}
    }
    return plan,nil
}

// Only the verified target Core knows its plugin protocol. Hand it the same
// signed bytes. Never run a fresh online plugin upgrade after switching Core.
func finishPlugins(cmd *cobra.Command,d dependencies,executable string,b *bundle,needed bool)error{
    if !needed{return nil}
    child:=exec.CommandContext(cmd.Context(),executable,"upgrade","--offline","-","--yes")
    child.Stdin=b.reader()
    child.Stdout=cmd.OutOrStdout()
    child.Stderr=cmd.ErrOrStderr()
    if err:=d.run(child);err!=nil{return fmt.Errorf("offline plugin activation failed: %w",err)}
    return nil
}

func activatePlugins(cmd *cobra.Command,plan []pending,b *bundle)(err error){
    var applied []pending
    defer func(){
        if err==nil{return}
        recovery:=&cobra.Command{}
        recovery.SetContext(context.Background())
        recovery.SetOut(cmd.OutOrStdout());recovery.SetErr(cmd.ErrOrStderr())
        for i:=len(applied)-1;i>=0;i--{
            p:=applied[i]
            e:=p.Rollback(recovery)
            if e==nil{
                var v string
                v,e=p.Installed()
                if e==nil&&v!=p.current{e=errors.New("previous version not restored")}
            }
            if e!=nil{err=errors.Join(err,fmt.Errorf("restore %s: %w",p.Name,e))}
        }
    }()
    for _,p:=range plan{
        if err=cmd.Context().Err();err!=nil{return err}
        name,e:=pluginName(p.Name,b.version);if e!=nil{return e}
        data:=b.files[name]
        if len(data)==0||p.Activate==nil||p.Rollback==nil{return fmt.Errorf("missing offline handler or payload for %s",p.Name)}
        if v,e:=p.Installed();e!=nil||v!=p.current{return fmt.Errorf("%s changed during upgrade",p.Name)}
        if e=p.Activate(cmd,b.version,data);e!=nil{return fmt.Errorf("activate %s: %w",p.Name,e)}
        applied=append(applied,p)
        if v,e:=p.Installed();e!=nil||v!=b.version{return fmt.Errorf("%s installed version does not match target",p.Name)}
        fmt.Fprintf(cmd.OutOrStdout(),"Updated %s to v%s.\n",p.Name,b.version)
    }
    return nil
}
