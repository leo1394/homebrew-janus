package upgrade

import (
    "context"
    "bytes"
    "errors"
    "os"
    "os/exec"
    "path/filepath"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "io"
    "strings"
    "testing"
)
func TestVersionOrdering(t *testing.T){
    for _,tc:=range []struct{a,b string;want int}{{"1.9.0","v1.10.0",-1},{"v1.10.0","1.9.0",1},{"1.0.0","1.0.0",0},{"2.0.0","1.99.99",1}}{got,err:=Compare(tc.a,tc.b);if err!=nil||got!=tc.want{t.Fatal(tc,got,err)}}
    for _,bad:=range []string{"0.1.0-dev","1.0","01.0.0","1.0.0-rc1","999999999999999999999.0.0"}{if _,err:=parse(bad);err==nil{t.Fatal("invalid version accepted",bad)}}
}
func TestConfirmationDefaultsToNo(t *testing.T){
    for _,tc:=range []struct{in string;yes bool}{{"y\n",true},{"YES\n",true},{" yes \n",true},{"n\n",false},{"\n",false},{"",false},{"maybe\n",false},{"yes",false}}{if got:=confirm(strings.NewReader(tc.in));got!=tc.yes{t.Fatal(tc,got)}}
}
func TestReleaseMetadata(t *testing.T){
    for _,tc:=range []struct{body string;status int;ok bool}{{`{"tag_name":"v1.10.0"}`,200,true},{`{"tag_name":"v1.0.0-rc1","prerelease":true}`,200,false},{`{"tag_name":"v1.0.0","draft":true}`,200,false},{`{`,200,false},{`{}`,404,false}}{
        fetch:=func(context.Context,string)([]byte,error){if tc.status!=200{return nil,errors.New("HTTP error")};return []byte(tc.body),nil}
        _,got,err:=latest(context.Background(),fetch);if (err==nil)!=tc.ok{t.Fatal(tc,got,err)}
    }
}

func TestUpgradeOutcomes(t *testing.T){
    cases:=[]struct{name,current,next,input string;interactive,yes bool;runError,verifyError bool;wantRun bool;wantError bool;want string}{
        {name:"current",current:"1.10.0",next:"1.10.0",want:"already on the latest"},
        {name:"ahead",current:"1.11.0",next:"1.10.0",want:"no downgrade"},
        {name:"development",current:"0.1.0-dev",next:"1.10.0",wantError:true,want:"development build"},
        {name:"noninteractive",current:"1.9.0",next:"1.10.0",wantError:true,want:"rerun interactively"},
        {name:"no",current:"1.9.0",next:"1.10.0",input:"no\n",interactive:true,want:"cancelled"},
        {name:"empty",current:"1.9.0",next:"1.10.0",input:"\n",interactive:true,want:"cancelled"},
        {name:"EOF",current:"1.9.0",next:"1.10.0",interactive:true,want:"cancelled"},
        {name:"invalid",current:"1.9.0",next:"1.10.0",input:"maybe\n",interactive:true,want:"cancelled"},
        {name:"yes",current:"1.9.0",next:"1.10.0",input:"YES\n",interactive:true,wantRun:true,want:"Successfully upgraded"},
        {name:"flag",current:"1.9.0",next:"1.10.0",yes:true,wantRun:true,want:"Successfully upgraded"},
        {name:"failed install",current:"1.9.0",next:"1.10.0",yes:true,runError:true,wantRun:true,wantError:true,want:"upgrade failed"},
        {name:"failed verify",current:"1.9.0",next:"1.10.0",yes:true,verifyError:true,wantRun:true,wantError:true,want:"verification failed"},
    }
    for _,tc:=range cases{t.Run(tc.name,func(t *testing.T){
        calls:=0
        d:=testDependencies(tc.current,tc.next)
        d.interactive=func()bool{return tc.interactive}
        d.run=func(c *exec.Cmd)error{calls++;if c.Args[0]!="/bin/bash"||!strings.Contains(strings.Join(c.Args," "),"--version 1.10.0"){t.Fatal(c.Args)};if tc.runError{return errors.New("download checksum mismatch")};return nil}
        d.output=func(c *exec.Cmd)([]byte,error){if tc.verifyError{return nil,errors.New("cannot execute installed version")};return []byte(metadata.DisplayName+" version "+tc.next+" (2026-11-19)\n"+metadata.Repository+"\n"),nil}
        cmd:=command(d);var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetIn(strings.NewReader(tc.input));if tc.yes{cmd.SetArgs([]string{"--yes"})}else{cmd.SetArgs([]string{})}
        err:=cmd.Execute();text:=out.String();if err!=nil{text+=err.Error()};if (err!=nil)!=tc.wantError||!strings.Contains(text,tc.want)||(calls>0)!=tc.wantRun{t.Fatal(text,err,calls)}
    })}
}
func testDependencies(current,next string)dependencies{
    return dependencies{version:current,fetch:func(context.Context,string)([]byte,error){return []byte(`{"tag_name":"v`+next+`"}`),nil},executable:func()(string,error){return "/fixture/bin/janus",nil},owner:func(string)(target,error){return target{prefix:"/fixture",script:"/fixture/share/janus/install.sh"},nil},interactive:func()bool{return false},run:func(*exec.Cmd)error{return nil},output:func(*exec.Cmd)([]byte,error){return nil,errors.New("unexpected output call")},lookPath:func(string)(string,error){return "",errors.New("not on PATH")}}
}
func TestUpgradeMetadataFailureNeverMeansLatest(t *testing.T){
    d:=testDependencies("1.0.0","1.1.0");d.fetch=func(context.Context,string)([]byte,error){return nil,errors.New("offline")}
    cmd:=command(d);var out bytes.Buffer;cmd.SetOut(&out);cmd.SetArgs([]string{})
    if err:=cmd.Execute();err==nil||!strings.Contains(err.Error(),"release check failed")||strings.Contains(out.String(),"latest version"){t.Fatal(out.String(),err)}
}
func TestHomebrewUpgrade(t *testing.T){
    const formula="owner/tap/janus"
    for _,tc:=range []struct{
        name,versions,problem,wantErr string
        pulls,installs int
    }{
        {"local match","22","","",0,1},
        {"behind","122","","",1,1},
        {"still behind","11","","expected GitHub release",1,0},
        {"ahead","3","","expected GitHub release",0,0},
        {"changed after confirmation","23","","target changed",0,0},
        {"wrong owner","2","wrong name","does not identify",0,0},
        {"local edits","1","dirty","local changes",0,0},
        {"detached","1","detached","tracking",0,0},
        {"timeout","1","timeout","timed out",1,0},
        {"network","1","network","name resolution failed",1,0},
        {"cancel","2","decline","",0,0},
    }{t.Run(tc.name,func(t *testing.T){
        dir:=t.TempDir()
        if err:=os.Mkdir(filepath.Join(dir,".git"),0700);err!=nil{t.Fatal(err)}
        d:=testDependencies("1.0.0","1.2.0")
        d.owner=func(string)(target,error){return target{brew:"/fixture/brew",formula:formula},nil}
        checks,pulls,installs:=0,0,0
        checkBrew:=func(c *exec.Cmd){
            t.Helper()
            if c.Args[0]!="/fixture/brew"{t.Fatal(c.Args)}
            for _,key:=range []string{"HOMEBREW_NO_AUTO_UPDATE=1","HOMEBREW_NO_INSTALL_FROM_API=1"}{
                if !strings.Contains("\n"+strings.Join(c.Env,"\n")+"\n","\n"+key+"\n"){t.Fatal("missing",key)}
            }
        }
        d.run=func(c *exec.Cmd)error{
            checkBrew(c)
            if strings.Join(c.Args[1:]," ")!="upgrade --formula "+formula{t.Fatal(c.Args)}
            installs++;return nil
        }
        d.output=func(c *exec.Cmd)([]byte,error){
            if c.Args[0]=="git"{
                if c.Dir!=dir||!strings.Contains(strings.Join(c.Env,"\n"),"GIT_ALLOW_PROTOCOL=https"){t.Fatal(c.Args,c.Dir)}
                switch c.Args[1]{
                case "status":
                    if tc.problem=="detached"{return []byte("## HEAD (no branch)\n"),nil}
                    status:="## main...origin/main [behind 1]\n"
                    if tc.problem=="dirty"{status+=" M Formula/janus.rb\n"}
                    return []byte(status),nil
                case "pull":
                    if !strings.Contains(strings.Join(c.Args," "),"--ff-only")||!strings.HasSuffix(strings.Join(c.Args," ")," origin main"){t.Fatal(c.Args)}
                    pulls++
                    if tc.problem=="timeout"{return nil,context.DeadlineExceeded}
                    if tc.problem=="network"{return nil,&exec.ExitError{Stderr:[]byte("fatal: https://private-value@example.invalid/ Could not resolve host")}}
                    return nil,nil
                }
            }
            if c.Args[0]=="/fixture/bin/janus"&&c.Args[1]=="version"{
                return []byte(metadata.DisplayName+" version 1.2.0 (2026-11-19)\n"+metadata.Repository+"\n"),nil
            }
            checkBrew(c)
            switch strings.Join(c.Args[1:]," "){
            case "--repo owner/tap":return []byte(dir+"\n"),nil
            case "info --json=v2 --formula "+formula:
                if checks>=len(tc.versions){t.Fatal("unexpected Formula check")}
                v:="1."+tc.versions[checks:checks+1]+".0";checks++
                name:=formula;if tc.problem=="wrong name"{name="another/tap/janus"}
                return []byte(`{"formulae":[{"full_name":"`+name+`","versions":{"stable":"`+v+`"}}]}`),nil
            case "--prefix "+formula:return []byte("/fixture\n"),nil
            }
            t.Fatal(c.Args);return nil,nil
        }
        d.interactive=func()bool{return true}
        cmd:=command(d);cmd.SetOut(io.Discard);cmd.SetErr(io.Discard)
        if tc.problem=="decline"{cmd.SetArgs([]string{});cmd.SetIn(strings.NewReader("n\n"))}else{cmd.SetArgs([]string{"--yes"})}
        err:=cmd.Execute()
        if err!=nil&&strings.Contains(err.Error(),"private-value"){t.Fatal("raw Git diagnostics leaked")}
        if (err!=nil)!=(tc.wantErr!="")||err!=nil&&!strings.Contains(err.Error(),tc.wantErr)||checks!=len(tc.versions)||pulls!=tc.pulls||installs!=tc.installs{
            t.Fatal(err,checks,pulls,installs)
        }
    })}
}
