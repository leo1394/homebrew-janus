package cli

import (
    "bytes"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strings"
    "testing"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestApprovalSSHRequiresExplicitOwnerInput(t *testing.T){
    if runtime.GOOS!="darwin"{t.Skip("Mac owner authentication")}
    t.Setenv("SSH_CONNECTION","private terminal")
    s:=store.Store{Root:filepath.Join(t.TempDir(),"devices")}
    _,err:=execute(t,s,"approval","set","--mode","local")
    if err==nil||!strings.Contains(err.Error(),"--input tty"){t.Fatal("SSH attempted GUI",err)}
    t.Setenv("JANUS_NONINTERACTIVE","1")
    _,err=execute(t,s,"approval","set","--input","tty")
    if err==nil||!strings.Contains(err.Error(),"private foreground terminal"){t.Fatal("non-interactive authentication accepted",err)}
}

func TestApprovalMenuAvailability(t *testing.T){
    for _,tc:=range []struct{phones phoneAvailability;disabled string}{
        {phoneAvailability{single:"setup",quorum:"setup"},"remote either both quorum"},
        {phoneAvailability{count:1,quorum:"pair another"},"quorum"},
        {phoneAvailability{count:2},""},
    }{
        choices:=approvalChoices("local",tc.phones,false)
        if len(choices)!=5||!strings.Contains(choices[0].Name,"current"){t.Fatal(choices)}
        for _,c:=range choices{
            if c.Disabled!=strings.Contains(tc.disabled,c.Path)||c.Disabled!=(c.DisabledReason!=""){t.Fatal(c)}
        }
    }
    d:=diagnoseFailure("janus approval set",errApprovalOwner)
    if d.stage!="macOS owner verification"||!strings.Contains(strings.Join(d.actions," "),"--input tty"){t.Fatal(d)}
}

func TestApprovalBatchTargets(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"devices")}
    a,_,e:=s.Add("alice","one.test",22);if e!=nil{t.Fatal(e)}
    b,_,e:=s.Add("bob","two.test",22);if e!=nil{t.Fatal(e)}
    m:=&managedFixture{mode:"local"}
    cmd,e:=New(Options{Store:s,Runtime:m});if e!=nil{t.Fatal(e)}
    var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out)
    cmd.SetArgs([]string{"approval","set",a.ID,b.Name,displayID(a.ID),"--mode","either","--json"})
    if e=cmd.Execute();e!=nil||!strings.HasPrefix(out.String(),"[")||strings.Count(out.String(),"\"mode\":\"either\"")!=2{t.Fatal(e,out.String())}
    if _,e=approvalDevices(cmd,[]janus.Profile{a,b},[]string{a.ID,"unknown"},true);e==nil{t.Fatal("unknown device accepted")}
}

func TestApprovalPickerHelper(t *testing.T){
    if os.Getenv("JANUS_APPROVAL_PICKER_TEST")!="1"{return}
    cmd:=&cobra.Command{}
    rows:=[]janus.Profile{{ID:"terminal:one",Name:"first"},{ID:"terminal:two",Name:"second"}}
    chosen,e:=approvalDevices(cmd,rows,nil,true)
    if e!=nil||len(chosen)!=2{t.Fatal(e,chosen)}
    title,current:=approvalTitle(chosen,map[string]approvalSettings{"terminal:one":{Mode:"remote"},"terminal:two":{Mode:"local"}})
    mode,e:=chooseApproval(cmd,title,approvalChoices(current,phoneAvailability{single:"Run janus approval pair",quorum:"Run janus approval pair"},false))
    if e!=nil||mode!="local"{t.Fatal(e,mode)}
}

func TestApprovalPickerPTY(t *testing.T){
    path,e:=os.Executable();if e!=nil{t.Fatal(e)}
    script:=`import os,pty,subprocess,sys,termios,fcntl,struct,select,time
master,slave=pty.openpty()
fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',30,120,0,0))
env=dict(os.environ,JANUS_APPROVAL_PICKER_TEST="1",TERM="xterm-256color")
env.pop("NO_COLOR",None)
p=subprocess.Popen([sys.argv[1],"-test.run=^TestApprovalPickerHelper$"],stdin=slave,stdout=slave,stderr=slave,env=env)
buf=b''
def wait(marker):
 global buf
 deadline=time.monotonic()+5
 while marker not in buf and time.monotonic()<deadline:
  if select.select([master],[],[],0.1)[0]: buf+=os.read(master,65536)
  elif p.poll() is not None: break
 assert marker in buf,(marker,buf[-650:])
 buf=buf.partition(marker)[2]
try:
 wait(b'Select approval devices')
 os.write(master,b'A\r')
 wait(b'2 devices')
 wait(b'mixed policies')
 wait(b'\x1b[1;31m  [-] Phone only')
 os.write(master,b'j ')
 wait(b'\x1b[1;31mRun janus approval pair')
 os.write(master,b'k \r')
 wait(b'PASS')
 assert p.wait(timeout=3)==0
finally:
 if p.poll() is None: p.kill();p.wait()
 os.close(master);os.close(slave)
`
    if out,e:=exec.Command("python3","-c",script,path).CombinedOutput();e!=nil{t.Fatalf("%v %s",e,out)}
}

func TestApprovalModes(t *testing.T){
    for _,mode:=range []string{"local","remote","either","both"}{
        if !validApproval(mode,0)||validApproval(mode,2){t.Fatal("threshold on single owner policy",mode)}
    }
    for _,mode:=range []string{"","all","LOCAL","local ","quorum"}{
        if validApproval(mode,0){t.Fatal("ambiguous mode",mode)}
    }
    for _,n:=range []int{-1,1,17}{
        if validApproval("quorum",n){t.Fatal("invalid threshold",n)}
    }
    if !validApproval("quorum",2)||!validApproval("quorum",16){t.Fatal("valid threshold")}
    q:=approvalSettings{"quorum",2,[]string{"a","b","c"}}
    if approvalLabel(q)!="quorum 2/3"{t.Fatal("threshold display")}
    if strings.Contains(approvalLabel(approvalSettings{}),"local"){t.Fatal("unknown treated as local")}
}

func TestApprovalAddressRequiredOnlyForPhonePolicyChanges(t *testing.T){
    for _,mode:=range []string{"remote","either","both","quorum"}{
        if !needsApprovalAddress(map[string]any{"op":"set","mode":mode}){t.Fatal(mode)}
    }
    if !needsApprovalAddress(map[string]any{"op":"phones","mode":"quorum"}){t.Fatal("interactive quorum")}
    for _,q:=range []map[string]any{{"op":"set","mode":"local"},{"op":"show"},{"op":"phones"},{"op":"pair"}}{
        if needsApprovalAddress(q){t.Fatal("unexpected transport dependency",q)}
    }
}

func TestApprovalAddressGuidance(t *testing.T){
    for _,err:=range []error{errApprovalAddress,errApprovalService}{
        d:=diagnoseFailure("janus approval set",err)
        steps:=strings.Join(d.actions,"\n")
        for _,want:=range []string{"janus approval transport show","sudo janus approval transport set private --private-endpoint","sudo janus approval transport set relay --relay-origin"}{
            if d.stage==""||!strings.Contains(steps,want){t.Fatal("missing notification address guidance",want)}
        }
    }
}
