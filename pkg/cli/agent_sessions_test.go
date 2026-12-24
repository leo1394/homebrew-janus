package cli

import (
    "bytes"
    "encoding/json"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestAgentSessionCommands(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    p,_,err:=s.AddAgent("agent","host",7263,"subsystem");if err!=nil{t.Fatal(err)}
    for _,operation:=range []string{"list","stop","delete","rename","history"}{
        r:=&agentFake{advertised:[]string{"session."+operation}}
        cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
        args:=[]string{"agent","session",operation,p.Name}
        if operation!="list"{args=append(args,"s1")}
        if operation=="rename"{args=append(args,"部署检查")}
        var out bytes.Buffer
        cmd.SetOut(&out);cmd.SetArgs(args)
        if err=cmd.Execute();err!=nil{t.Fatal(err)}
        if operation=="history"{if out.String()!="[user]\nhello\n\n"{t.Fatal(out.String())}}else if !json.Valid(out.Bytes()){t.Fatal(out.String())}
        r.mu.Lock();methods:=strings.Join(r.methods,",");r.mu.Unlock()
        if methods!="initialize,agent.info,session."+operation{t.Fatal(methods)}
        if operation=="history"||operation=="rename"{
            var params map[string]string
            if err:=json.Unmarshal(r.params[2],&params);err!=nil||params["sessionId"]!="s1"{t.Fatal(params,err)}
            if operation=="rename"&&(len(params)!=2||params["name"]!="部署检查"){t.Fatal(params)}
            if operation=="history"&&len(params)!=1{t.Fatal(params)}
        }
    }
}

func TestSessionManagerPTYHelper(t *testing.T){
    if os.Getenv("JANUS_SESSION_MANAGER_TEST")!="1"{return}
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    if _,_,err:=s.Add("shell","ssh.example",22);err!=nil{t.Fatal(err)}
    if _,_,err:=s.AddAgent("agent","pi.example",7263,"subsystem");err!=nil{t.Fatal(err)}
    r:=&agentFake{mfa:true,advertised:[]string{"session.list","session.stop","session.delete"},sessionRows:[]a2x.Session{
        {ID:"busy",Title:"First",ProcessState:"running"},
        {ID:"idle",Title:"Second",ProcessState:"exited"},
    }}
    cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
    cmd.SetArgs([]string{"agent","session"})
    if err=cmd.Execute();err!=nil{t.Fatal(err)}
    r.mu.Lock();defer r.mu.Unlock()
    if r.prompts!=1||len(r.seenProfiles)!=1{t.Fatal("unexpected reauthentication")}
    var calls []string
    for i,method:=range r.methods{
        if method=="session.stop"||method=="session.delete"{
            var params struct{SessionID string}
            if err:=json.Unmarshal(r.params[i],&params);err!=nil{t.Fatal(err)}
            method+=" "+params.SessionID
        }
        calls=append(calls,method)
    }
    want:="initialize,auth.verify,agent.info,session.list,session.list,session.delete busy,session.delete idle,session.list,session.stop busy,session.list"
    if strings.Join(calls,",")!=want{t.Fatal(calls)}
}

func TestSessionManagerPTY(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("python3 required for PTY fixture")}
    executable,err:=os.Executable();if err!=nil{t.Fatal(err)}
    script:=`import os,pty,subprocess,sys,fcntl,struct,termios,time,select
master,slave=pty.openpty()
fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',25,120,0,0))
env=dict(os.environ,JANUS_SESSION_MANAGER_TEST='1',NO_COLOR='')
p=subprocess.Popen([sys.argv[1],'-test.run=^TestSessionManagerPTYHelper$'],stdin=slave,stdout=slave,stderr=slave,env=env)
output=b''
def wait_for(marker):
 global output
 deadline=time.monotonic()+6
 while marker not in output and time.monotonic()<deadline:
  if select.select([master],[],[],0.1)[0]: output+=os.read(master,65536)
  elif p.poll() is not None: break
 assert marker in output,(marker,output[-900:])
 before,_,output=output.partition(marker)
 return before
try:
 devices=wait_for(b'[q/Esc] quit')
 assert b'agent@pi.example' in devices and b'shell@ssh.example' not in devices
 os.write(master,b' \r')
 rows=wait_for(b'[d] delete')
 assert b'running  busy' in rows and b'exited  idle' in rows
 os.write(master,b' l')
 wait_for(b'\x1b[?1049l')
 wait_for(b'selected 1')
 os.write(master,b' d')
 wait_for(b'Select one or more sessions')
 os.write(master,b' jd')
 wait_for(b'delete 1 selected?')
 os.write(master,b'n')
 wait_for(b'(Enter to submit) n')
 os.write(master,b'\r d')
 wait_for(b'delete 2 selected?')
 os.write(master,b'y')
 wait_for(b'(Enter to submit) y')
 os.write(master,b'\r')
 wait_for(b'stop first')
 os.write(master,b' s')
 wait_for(b'stop 1 selected?')
 os.write(master,b'y\r')
 wait_for(b'stop: 1 succeeded')
 os.write(master,b'q')
 wait_for(b'PASS')
 assert p.wait(timeout=4)==0
finally:
 if p.poll() is None: p.kill();p.wait()
 os.close(master);os.close(slave)
`
    command:=exec.Command("python3","-c",script,executable)
    if output,err:=command.CombinedOutput();err!=nil{t.Fatalf("%v\n%s",err,output)}
}
