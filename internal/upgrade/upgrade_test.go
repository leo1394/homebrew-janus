package upgrade

import (
    "context"
    "crypto/sha256"
    "fmt"
    "bytes"
    "errors"
    "os"
    "os/exec"
    "io"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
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
    remote,_:=pluginName("remote-approval",next)
    mobile,_:=pluginName("mobile-devices",next)
    sum:=""
    for _,name:=range []string{coreName(next),remote,mobile,"janus-"+next+".arm64_sonoma.bottle.tar.gz","janus--"+next+".arm64_sonoma.bottle.tar.gz"}{
        if name!=""{sum+=fmt.Sprintf("%x  %s\n",sha256.Sum256([]byte("data")),name)}
    }
    return dependencies{version:current,fetch:func(_ context.Context,url string)([]byte,error){
        if url==download.LatestURL{return []byte(`{"tag_name":"v`+next+`"}`),nil}
        if url==releaseBase(next)+"SHA256SUMS"{return []byte(sum),nil}
        if url==releaseBase(next)+"SHA256SUMS.sig"{return []byte("test signature"),nil}
        return nil,errors.New("unexpected URL")
    },verify:func(v string,sums,sig []byte)error{
        if v!=next||string(sums)!=sum||string(sig)!="test signature"{return errors.New("invalid release signature")}
        return nil
    },archive:func(context.Context,download.Asset,io.Writer)([]byte,error){return []byte("data"),nil},
    prepare:func(*bundle,string)(string,func(),error){return "/fixture/stage",func(){},nil},
    executable:func()(string,error){return "/fixture/bin/janus",nil},owner:func(string)(target,error){return target{prefix:"/fixture",script:"/fixture/share/janus/install.sh"},nil},interactive:func()bool{return false},run:func(*exec.Cmd)error{return nil},output:func(*exec.Cmd)([]byte,error){return nil,errors.New("unexpected output call")},lookPath:func(string)(string,error){return "",errors.New("not on PATH")}}
}
func TestUpgradeMetadataFailureNeverMeansLatest(t *testing.T){
    d:=testDependencies("1.0.0","1.1.0");d.fetch=func(context.Context,string)([]byte,error){return nil,errors.New("offline")}
    cmd:=command(d);var out bytes.Buffer;cmd.SetOut(&out);cmd.SetArgs([]string{})
    if err:=cmd.Execute();err==nil||!strings.Contains(err.Error(),"release check failed")||strings.Contains(out.String(),"latest version"){t.Fatal(out.String(),err)}
}
func TestHomebrewUpgrade(t *testing.T){
    t.Setenv("HOMEBREW_NO_INSTALL_FROM_API","1")
    t.Setenv("HOMEBREW_NO_INSTALL_UPGRADE","1")
    t.Setenv("GIT_ALLOW_PROTOCOL","https")
    const bottle="/fixture/janus-1.2.0.arm64_sonoma.bottle.tar.gz"
    for _,tc:=range []struct{
        name,problem,wantErr string
        installs int
    }{
        {"local bottle","","",1},
        {"original tap","legacy","",1},
        {"timeout after linking","linked","Janus Core v1.2.0 was verified at /fixture/opt/janus/bin/janus",1},
        {"timeout before linking","old","upgrade failed: timed out",1},
        {"invalid prefix after failure","bad prefix","upgrade failed: timed out",1},
        {"interrupted installation","interrupted","context canceled",1},
        {"wrong owner","wrong name","ambiguous Homebrew ownership",0},
        {"checksum failure","invalid","prepare Homebrew bottle",0},
        {"cancel","decline","",0},
    }{t.Run(tc.name,func(t *testing.T){
        d:=testDependencies("1.0.0","1.2.0")
        formula:=janusTap+"/janus";if tc.problem=="legacy"{formula=legacyJanusTap+"/janus"};if tc.problem=="wrong name"{formula="other/tap/janus"}
        d.owner=func(string)(target,error){return target{brew:"/fixture/brew",formula:formula},nil}
        installs,prepared,cleaned:=0,0,0
        d.bottle=func(_ *bundle,next,tap string)(string,func(),error){
            if next!="1.2.0"||tap+"/janus"!=formula{t.Fatal(next,tap)}
            if tc.problem=="invalid"{return "",nil,errors.New("checksum mismatch")}
            prepared++
            return bottle,func(){cleaned++},nil
        }
        checkBrew:=func(c *exec.Cmd){
            t.Helper()
            if c.Args[0]!="/fixture/brew"{t.Fatal(c.Args)}
            env:="\n"+strings.Join(c.Env,"\n")+"\n"
            for _,key:=range []string{"HOMEBREW_NO_INSTALL_FROM_API=","HOMEBREW_NO_INSTALL_UPGRADE=","GIT_ALLOW_PROTOCOL=https"}{
                if strings.Contains(env,"\n"+key){t.Fatal("unexpected",key)}
            }
            for _,key:=range []string{"HOMEBREW_NO_AUTO_UPDATE=1","HOMEBREW_NO_INSTALL_CLEANUP=1","HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1","GIT_ALLOW_PROTOCOL="}{
                if !strings.Contains(env,"\n"+key+"\n"){t.Fatal("missing",key)}
            }
        }
        d.run=func(c *exec.Cmd)error{
            checkBrew(c)
            if strings.Join(c.Args[1:]," ")!="install --formula "+bottle||cleaned!=0{t.Fatal(c.Args)}
            if c.SysProcAttr==nil||!c.SysProcAttr.Setpgid||c.Cancel==nil{t.Fatal("brew descendants can survive cancellation")}
            installs++
            switch tc.problem{
            case "linked","old","bad prefix":return context.DeadlineExceeded
            case "interrupted":return context.Canceled
            }
            return nil
        }
        d.output=func(c *exec.Cmd)([]byte,error){
            if c.Args[0]=="/fixture/opt/janus/bin/janus"&&c.Args[1]=="version"{
                v:="1.2.0";if tc.problem=="old"{v="1.0.0"}
                return []byte(metadata.DisplayName+" version "+v+" (2026-11-19)\n"+metadata.Repository+"\n"),nil
            }
            checkBrew(c)
            if strings.Join(c.Args[1:]," ")!="--prefix"||tc.problem=="interrupted"{t.Fatal(c.Args)}
            if tc.problem=="bad prefix"{return []byte("relative\n"),nil}
            return []byte("/fixture\n"),nil
        }
        d.interactive=func()bool{return true}
        cmd:=command(d);cmd.SetOut(io.Discard);cmd.SetErr(io.Discard)
        if tc.problem=="decline"{cmd.SetArgs([]string{});cmd.SetIn(strings.NewReader("n\n"))}else{cmd.SetArgs([]string{"--yes"})}
        err:=cmd.Execute()
        if (err!=nil)!=(tc.wantErr!="")||err!=nil&&!strings.Contains(err.Error(),tc.wantErr)||prepared!=tc.installs||installs!=tc.installs||cleaned!=prepared{
            t.Fatal(err,prepared,installs,cleaned)
        }
    })}
}

func TestBottleSelection(t *testing.T){
    const name="janus-1.2.0.arm64_sonoma.bottle.tar.gz"
    line:=strings.Repeat("a",64)+"  "+name+"\n"
    for _,bad:=range []string{"",line+line,strings.Replace(line,"1.2.0","1.2.1",1),strings.Replace(line,"arm64","../arm64",1)}{
        if _,_,err:=bottleAsset([]byte(bad),"1.2.0",janusTap);err==nil{t.Fatal(bad)}
    }
    asset,digest,err:=bottleAsset([]byte("deadbeef  janus_1.2.0_darwin_arm64.tar.gz\n"+line),"1.2.0",janusTap)
    if err!=nil||asset!=name||digest!=strings.Repeat("a",64){t.Fatal(asset,digest,err)}
    legacy:=strings.Replace(name,"janus-","janus--",1)
    manifest:=[]byte(line+strings.Repeat("b",64)+"  "+legacy+"\n")
    for _,tc:=range []struct{tap,want string}{{janusTap,name},{legacyJanusTap,legacy},{"other/tap",""}}{
        got,_,err:=bottleAsset(manifest,"1.2.0",tc.tap)
        if got!=tc.want||(err==nil)!=(tc.want!=""){t.Fatal(tc.tap,got,err)}
    }
    if _,_,err=bottleAsset([]byte(line),"1.2.0",legacyJanusTap);err==nil{t.Fatal("cross-tap fallback")}
    if err=verifyBottle([]byte("invalid"),"1.2.0",janusTap);err==nil{t.Fatal("invalid archive")}
}

func TestPublishedBottleDownload(t *testing.T){
    v:=os.Getenv("JANUS_TEST_BOTTLE_DOWNLOAD")
    if v==""{t.Skip("requires a published version and Homebrew")}
    home:=os.Getenv("HOME")
    t.Setenv("HOME",t.TempDir())
    b:=publishedBundle(t,v,target{brew:"brew",formula:legacyJanusTap+"/janus"})
    path,cleanup,err:=prepareBottle(b,v,legacyJanusTap)
    if err!=nil{t.Fatal(err)}
    defer cleanup()
    t.Setenv("HOME",home)
    cmd:=brewCommand(t.Context(),"brew","install","--dry-run","--formula",path)
    out,err:=cmd.CombinedOutput()
    if err!=nil||!strings.Contains(string(out),"janus")||strings.Contains(string(out),"Cloning into"){t.Fatal(string(out),err)}
}

func TestUbuntuUpgradeAuthorization(t *testing.T){
    const next="1.2.0"
    for _,tc:=range []struct{
        name,current,plugin,flag,wantArgs,wantError string
    }{
        {"current",next,next,"","",""},
        {"newer","1.3.0","","","",""},
        {"core","1.1.0","","","upgrade",""},
        {"plugin only",next,"1.1.0","","upgrade",""},
        {"both","1.1.0","1.1.0","--yes","upgrade --yes",""},
        {"explicit false","1.1.0","","--yes=false","upgrade",""},
        {"offline","1.1.0","","","","release check failed"},
        {"unmanaged","1.1.0","","","","unsupported Ubuntu installation"},
        {"no tty","1.1.0","","--yes","","interactive terminal"},
        {"authorization unavailable","1.1.0","","","upgrade","authorization unavailable"},
    }{t.Run(tc.name,func(t *testing.T){
        d:=testDependencies(tc.current,next)
        d.plugins=[]Plugin{{Name:"remote-approval",Installed:func()(string,error){return tc.plugin,nil}}}
        if tc.name=="offline"{d.fetch=func(context.Context,string)([]byte,error){return nil,errors.New("offline")}}
        if tc.name!="unmanaged"{d.executable=func()(string,error){return ubuntuCLI,nil}}
        d.interactive=func()bool{return tc.name!="no tty"}
        d.owner=func(string)(target,error){t.Fatal("privileged upgrade ran before authorization");return target{},nil}
        calls:=0
        d.elevate=func(c *exec.Cmd)error{
            calls++
            if c.Path!="/usr/bin/sudo"||strings.Join(c.Args," ")!="/usr/bin/sudo -- /usr/local/bin/janus upgrade --offline - --yes"{t.Fatal(c.Args)}
            b,e:=readBundle(c.Stdin,d.verify);if e!=nil||b.version!=next{t.Fatal(e)}
            if tc.name!="plugin only"&&len(b.files[coreName(next)])==0{t.Fatal("authorized without Core")}
            if tc.name=="authorization unavailable"{return errors.New(tc.name)}
            return nil
        }
        cmd:=command(d)
        var out bytes.Buffer
        cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetIn(strings.NewReader("y\n"));cmd.SetArgs([]string{})
        if tc.flag!=""{cmd.SetArgs([]string{tc.flag})}
        err:=cmd.Execute()
        if (tc.wantError=="")!=(err==nil)||err!=nil&&!strings.Contains(err.Error(),tc.wantError){t.Fatal(err,out.String())}
        if calls>1||(calls==1)!=(tc.wantArgs!=""){t.Fatal("authorization count",calls)}
        if strings.Count(out.String(),"[y/N]")>1{t.Fatal("duplicate confirmation")}
    })}
}
