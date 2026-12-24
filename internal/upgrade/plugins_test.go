package upgrade

import (
    "bytes"
    "context"
    "errors"
    "fmt"
    "io"
    "os/exec"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/metadata"
)

func TestUpgradeInstalledPlugins(t *testing.T){
    const next="1.2.0"
    for _,tc:=range []struct{
        name,core,mobile,remote,problem,wantCalls,wantError string
    }{
        {"both","1.1.0","1.0.0","0.1.0","","core remote-approval mobile-devices",""},
        {"homebrew","1.1.0","1.1.0","","brew","core mobile-devices",""},
        {"already current","1.2.0",next,next,"","",""},
        {"only installed","1.1.0","","0.1.0","","core remote-approval",""},
        {"repair","1.2.0","1.0.0",next,"","mobile-devices",""},
        {"newer plugin","1.1.0","1.3.0","","","","refusing downgrade"},
        {"broken record","1.1.0","1.0.0","","record","","inspect mobile-devices"},
        {"decline","1.1.0","1.0.0","0.1.0","cancel","",""},
        {"noninteractive repair",next,"1.0.0","","noninteractive","","--yes"},
        {"busy","1.1.0","1.0.0","0.1.0","busy","","installation unchanged"},
        {"missing asset","1.1.0","1.0.0","0.1.0","missing","","installation unchanged"},
        {"failed Core verification","1.1.0","1.0.0","","verify","core","verification failed"},
        {"independent failure","1.1.0","1.0.0","0.1.0","failure","core remote-approval mobile-devices","rerun 'janus upgrade'"},
        {"wrong readback","1.1.0","1.0.0","","wrong","core mobile-devices","does not match"},
    }{t.Run(tc.name,func(t *testing.T){
        d:=testDependencies(tc.core,next)
        versions:=map[string]string{"remote-approval":tc.remote,"mobile-devices":tc.mobile}
        var calls []string
        prepared:=map[string]bool{}
        for _,name:=range []string{"remote-approval","mobile-devices"}{
            d.plugins=append(d.plugins,Plugin{Name:name,Installed:func()(string,error){
                if tc.problem=="record"&&name=="mobile-devices"{return "",errors.New("invalid")}
                return versions[name],nil
            },Prepare:func(_ context.Context,data []byte,target string,_ io.Writer)error{
                if len(calls)>0||target!=next||!bytes.Contains(data,[]byte("v"+next)){t.Fatal("wrong preflight",calls,target)}
                if tc.problem=="busy"&&name=="remote-approval"||tc.problem=="missing"&&name=="mobile-devices"{return errors.New(tc.problem)}
                prepared[name]=true
                return nil
            }})
        }
        exe:="/fixture/bin/janus"
        if tc.core==next{d.owner=func(string)(target,error){t.Fatal("unexpected Core reinstall");return target{},nil}}
        if tc.problem=="brew"{
            exe="/updated/opt/janus/bin/janus"
            d.bottle=func(context.Context,string,string,io.Writer)(string,func(),error){return "/fixture/janus.bottle.tar.gz",func(){},nil}
            d.owner=func(string)(target,error){return target{brew:"/fixture/brew",formula:janusTap+"/janus"},nil}
        }
        verified:=tc.core==next
        d.output=func(c *exec.Cmd)([]byte,error){
            if c.Path=="/fixture/brew"{
                if c.Args[1]=="--prefix"{return []byte("/updated\n"),nil}
                t.Fatal(c.Args)
            }
            if c.Path!=exe||c.Args[1]!="version"{t.Fatal(c.Args)}
            if tc.problem=="verify"{return nil,errors.New("bad Core")}
            verified=true
            return []byte(fmt.Sprintf("%s version %s (2026-11-19)\n%s\n",metadata.DisplayName,next,metadata.Repository)),nil
        }
        d.run=func(c *exec.Cmd)error{
            if c.Path=="/bin/bash"||c.Path=="/fixture/brew"{calls=append(calls,"core");return nil}
            if !verified||c.Path!=exe||len(c.Args)!=4||c.Args[1]!="plugin"||c.Args[2]!="upgrade"{t.Fatal(c.Args)}
            name:=c.Args[3]
            if !prepared[name]||versions[name]==""{t.Fatal("unplanned plugin",name)}
            calls=append(calls,name)
            if tc.problem=="failure"&&name=="remote-approval"{return errors.New("restart failed")}
            if tc.problem!="wrong"{versions[name]=next}
            return nil
        }
        cmd:=command(d)
        var out bytes.Buffer
        cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs([]string{"--yes"})
        if tc.problem=="cancel"||tc.name=="both"{
            d.interactive=func()bool{return true}
            cmd=command(d);cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs([]string{})
            answer:="yes\n";if tc.problem=="cancel"{answer="no\n"}
            cmd.SetIn(strings.NewReader(answer))
        }
        if tc.problem=="noninteractive"{cmd.SetArgs([]string{})}
        err:=cmd.Execute()
        if (err!=nil)!=(tc.wantError!="")||err!=nil&&!strings.Contains(err.Error(),tc.wantError)||strings.Join(calls," ")!=tc.wantCalls{t.Fatal(err,calls,out.String())}
        if err!=nil&&strings.Contains(out.String(),"Successfully upgraded"){t.Fatal("false success",out.String())}
        if (tc.problem=="cancel"||tc.problem=="noninteractive")&&len(prepared)>0{t.Fatal("download without consent")}
        if tc.name=="both"&&(strings.Count(out.String(),"[y/N]")!=1||!strings.Contains(out.String(),"remote-approval: v0.1.0 -> v1.2.0")){t.Fatal(out.String())}
    })}
}
