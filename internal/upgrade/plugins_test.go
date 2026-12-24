package upgrade

import (
    "bytes"
    "context"
    "errors"
    "fmt"
    "io"
    "os/exec"
    "runtime"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/spf13/cobra"
)

func TestUpgradeInstalledPlugins(t *testing.T){
    const next="1.2.0"
    for _,tc:=range []struct{
        name,core,mobile,remote,problem,wantCalls,wantError string
    }{
        {"both","1.1.0","1.0.0","0.1.0","","core remote-approval mobile-devices",""},
        {"homebrew","1.1.0","1.1.0","","brew","core mobile-devices",""},
        {"already current",next,next,next,"","",""},
        {"only installed","1.1.0","","0.1.0","","core remote-approval",""},
        {"repair",next,"1.0.0",next,"","mobile-devices",""},
        {"remote repair",next,"","1.0.0","","remote-approval",""},
        {"newer plugin","1.1.0","1.3.0","","","","refusing downgrade"},
        {"broken record","1.1.0","1.0.0","","record","","inspect mobile-devices"},
        {"decline","1.1.0","1.0.0","0.1.0","cancel","",""},
        {"noninteractive repair",next,"1.0.0","","noninteractive","","--yes"},
        {"busy","1.1.0","1.0.0","0.1.0","busy","","installation unchanged"},
        {"missing asset","1.1.0","1.0.0","","missing","","installation unchanged"},
        {"failed Core verification","1.1.0","1.0.0","","verify","core","verification failed"},
        {"failure rolls back earlier plugin",next,"1.0.0","0.1.0","failure","remote-approval mobile-devices undo-remote-approval","restart failed"},
        {"wrong readback",next,"","1.0.0","wrong","remote-approval undo-remote-approval","does not match"},
    }{t.Run(tc.name,func(t *testing.T){
        if runtime.GOOS!="darwin"&&tc.mobile!=""{t.Skip("mobile-devices is macOS only")}
        d:=testDependencies(tc.core,next)
        versions:=map[string]string{"remote-approval":tc.remote,"mobile-devices":tc.mobile}
        var calls []string
        for _,name:=range []string{"remote-approval","mobile-devices"}{
            prior:=versions[name]
            d.plugins=append(d.plugins,Plugin{Name:name,Installed:func()(string,error){
                if tc.problem=="record"&&name=="mobile-devices"{return "",errors.New("invalid")}
                return versions[name],nil
            },Activate:func(_ *cobra.Command,v string,data []byte)error{
                if v!=next||string(data)!="data"||versions[name]==""{t.Fatal("unplanned activation")}
                calls=append(calls,name)
                if tc.problem=="failure"&&name=="mobile-devices"{return errors.New("restart failed")}
                if tc.problem!="wrong"{versions[name]=v}
                return nil
            },Rollback:func(*cobra.Command)error{calls=append(calls,"undo-"+name);versions[name]=prior;return nil}})
        }
        d.archive=func(_ context.Context,a download.Asset,_ io.Writer)([]byte,error){
            if len(calls)>0{t.Fatal("network after installation")}
            if tc.problem=="busy"||tc.problem=="missing"{return nil,errors.New(tc.problem)}
            return []byte("data"),nil
        }
        if tc.core==next{d.owner=func(string)(target,error){t.Fatal("unexpected Core reinstall");return target{},nil}}
        if tc.problem=="brew"{
            d.bottle=func(*bundle,string,string)(string,func(),error){return "/fixture/janus.bottle.tar.gz",func(){},nil}
            d.owner=func(string)(target,error){return target{brew:"/fixture/brew",formula:janusTap+"/janus"},nil}
        }
        d.output=func(c *exec.Cmd)([]byte,error){
            if c.Path=="/fixture/brew"{return []byte("/updated\n"),nil}
            if tc.problem=="verify"{return nil,errors.New("bad Core")}
            return []byte(fmt.Sprintf("%s version %s (2026-11-19)\n%s\n",metadata.DisplayName,next,metadata.Repository)),nil
        }
        d.run=func(c *exec.Cmd)error{
            if c.Path=="/bin/bash"||c.Path=="/fixture/brew"{calls=append(calls,"core")}
            if c.Path=="/fixture/brew"||tc.problem=="verify"{return nil}
            if c.Stdin==nil{t.Fatal("target Core has no offline package")}
            if c.Path!="/bin/bash"&&strings.Join(c.Args[1:]," ")!="upgrade --offline - --yes"{t.Fatal(c.Args)}
            target:=d
            target.version=next
            target.fetch=func(context.Context,string)([]byte,error){t.Fatal("fetched after switching Core");return nil,nil}
            child:=command(target);child.SetIn(c.Stdin);child.SetArgs([]string{"--offline","-","--yes"});child.SetOut(io.Discard);child.SetErr(io.Discard)
            return child.Execute()
        }
        cmd:=command(d);var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs([]string{"--yes"})
        if tc.problem=="cancel"{d.interactive=func()bool{return true};cmd=command(d);cmd.SetArgs([]string{});cmd.SetIn(strings.NewReader("n\n"));cmd.SetOut(io.Discard)}
        if tc.problem=="noninteractive"{cmd.SetArgs([]string{})}
        err:=cmd.Execute()
        if (err!=nil)!=(tc.wantError!="")||err!=nil&&!strings.Contains(err.Error(),tc.wantError)||strings.Join(calls," ")!=tc.wantCalls{t.Fatal(err,calls,out.String())}
    })}
}
