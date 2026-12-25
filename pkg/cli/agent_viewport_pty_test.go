package cli

import (
    "context"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net"
    "os"
    "os/exec"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

func TestViewportPTYHelper(t *testing.T){
    mode:=os.Getenv("JANUS_VIEWPORT_PTY");if mode==""{return}
    local,remote:=net.Pipe()
    client,err:=a2x.New(local,nil,nil);if err!=nil{t.Fatal(err)}
    defer client.Close()
    ctx,stop:=context.WithTimeout(context.Background(),12*time.Second);defer stop()
    done:=make(chan struct{})
    go func(){
        defer close(done);defer remote.Close()
        enc,dec:=json.NewEncoder(remote),json.NewDecoder(remote)
        notify:=func(method string,params any){enc.Encode(map[string]any{"jsonrpc":"2.0","method":method,"params":params})}
        hint:=func(seq int){notify("terminal.changed",map[string]any{"sessionId":"s","runId":"r","attachmentId":"a","seq":seq})}
        // Reattach after the raw replay buffer has dropped early frames.
        first:=47
        exit:=func(){
            last:=999;if mode=="legacy"{last=first}
            notify("terminal.exit",map[string]any{"sessionId":"s","runId":"r","code":0,"lastSeq":last})
        }
        seq:=0
        role:="control";if mode=="signal"||mode=="drop"{role="view"}
        for{
            var m struct{Method string;ID json.RawMessage;Params struct{
                ViewportVersion,Limit,Before int
                AfterSeq *int
                SessionID,AttachmentID,RunID,Data string
            }}
            if dec.Decode(&m)!=nil{return}
            p:=m.Params
            reply:=func(result any){enc.Encode(map[string]any{"jsonrpc":"2.0","id":m.ID,"result":result})}
            if m.Method=="terminal.snapshot"||m.Method=="terminal.scrollback"{
                if p.SessionID!="s"||p.AttachmentID!="a"||p.RunID!="r"{t.Error("missing attachment binding")}
            }
            switch m.Method{
            case "initialize":reply(map[string]any{"terminal":true,"terminalMultiplex":map[string]int{"version":1}})
            case "session.resume":reply(map[string]string{"sessionId":"s"})
            case "terminal.open":
                if p.ViewportVersion!=1{t.Error("missing negotiation")}
                a:=map[string]any{"role":role,"attachmentId":"a","runId":"r","epoch":1,"firstSeq":first,"lastSeq":first,"observeOnly":role=="view"}
                if mode=="exit"{a["firstSeq"]=1;a["outputGap"]=true}
                if mode!="legacy"{a["viewportVersion"]=1}
                raw:="RAW_INJECTION";if mode=="legacy"{raw="RAW_FALLBACK"}
                notify("terminal.data",map[string]any{"sessionId":"s","runId":"r","seq":first,"data":base64.StdEncoding.EncodeToString([]byte(raw))})
                reply(a)
            case "terminal.snapshot":
                if mode=="legacy"{t.Error("legacy snapshot");return}
                if mode=="exit"{
                    enc.Encode(map[string]any{"jsonrpc":"2.0","id":m.ID,"error":map[string]any{"code":-32000,"message":"run ended"}})
                    time.Sleep(20*time.Millisecond);exit();continue
                }
                full:=p.AfterSeq==nil
                if seq==0{
                    if !full{t.Error("initial delta")}
                    seq=first
                    for i:=first+1;i<=500;i++{hint(i)}
                    hint(4)
                }else{
                    if !full&&*p.AfterSeq!=seq&&!(seq==501&&*p.AfterSeq==500){t.Error("wrong delta base")}
                    if seq==first{seq=500}
                }
                s:=a2x.TerminalSnapshot{RunID:"r",Seq:uint64(seq),Full:full,Cols:80,Rows:6,CursorVisible:true,FirstLine:1,NextLine:3}
                if !full{s.BaseSeq=uint64(*p.AfterSeq)}
                s.Lines=[]a2x.ViewportLine{{Index:0,Text:fmt.Sprintf("LIVE-%d\x1b]52;c;x\a\x1b[?1049l",seq)}}
                if full{for i:=1;i<s.Rows;i++{s.Lines=append(s.Lines,a2x.ViewportLine{Index:int64(i)})}}
                reply(s)
            case "terminal.scrollback":
                if mode=="drop"{return}
                if p.Before!=3||p.Limit!=100{t.Error("bad scroll cursor")}
                reply(a2x.TerminalScrollback{RunID:"r",FirstLine:1,NextLine:3,Lines:[]a2x.ViewportLine{{Index:1,Text:"OLDER-1"},{Index:2,Text:"OLDER-2"}}})
            case "session.history":
                if p.SessionID!="s"{t.Error("wrong history session")}
                reply(historyResult{Messages:[]historyLine{{"user","NATIVE-MESSAGE"}}})
                hint(501)
                seq=501
            case "terminal.input":
                want:="z";if mode=="late"{want="exit\r"}
                if role!="control"||p.Data!=base64.StdEncoding.EncodeToString([]byte(want)){t.Error("unexpected remote input")}
                reply(struct{}{});exit()
            case "terminal.resize":if role!="control"{t.Error("viewer resized PTY")}
            case "terminal.detach":reply(struct{}{});return
            default:t.Errorf("unexpected method %s",m.Method);return
            }
        }
    }()
    if err=client.Initialize(ctx);err!=nil{t.Fatal(err)}
    if _,err=client.Open(ctx,"s");err!=nil{t.Fatal(err)}
    err=runAgentTerminalMode(ctx,client,os.Stdin,os.Stdout,"test",time.Minute,agentTerminalPreferences{mouse:"auto",viewport:true,history:true})
    <-done
    if mode=="drop"||mode=="signal"{if err==nil{t.Fatal("expected closure")}}else if err!=nil{t.Fatal(err)}
}

func TestViewportPTY(t *testing.T){
    exe,err:=os.Executable();if err!=nil{t.Fatal(err)}
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("python3 required for PTY fixture")}
    script:=`import os,pty,subprocess,sys,termios,fcntl,struct,select,time,signal
for mode in ('late','control','signal','drop','legacy','exit'):
 master,slave=pty.openpty()
 fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',6,80,0,0))
 before=termios.tcgetattr(slave)
 env=dict(os.environ,JANUS_VIEWPORT_PTY=mode,JANUS_DISABLE_VIEWPORT='0',TERM='xterm-256color')
 p=subprocess.Popen([sys.argv[1],'-test.run=^TestViewportPTYHelper$'],stdin=slave,stdout=slave,stderr=slave,env=env)
 output=b'';deadline=time.monotonic()+10;step=0
 while p.poll() is None and time.monotonic()<deadline:
  if select.select([master],[],[],.05)[0]: output+=os.read(master,65536)
  if mode=='late':
   if step==0 and b'LIVE-500' in output:
    os.write(master,b'\x1b[?25;2$y\x1b[?9;2$y\x1b[?100')
    time.sleep(.35)
    os.write(master,b'0;2$y\x1b[?1006;2$y\x1b[?2004;1$y\x1b[>4;2mexit\r');step=3
  elif mode=='legacy':
   if step==0 and b'RAW_FALLBACK' in output: os.write(master,b'z');step=3
  elif step==0 and b'LIVE-500' in output:
   os.write(master,b'\x1dm\x1b[5~');step=1
  elif step==1 and b'NATIVE-MESSAGE' in output and b'new output' in output:
   assert b'OLDER-1' in output and b'LIVE-501' not in output,output
   if mode=='signal': os.kill(p.pid,signal.SIGTERM);step=3
   else: os.write(master,b'bad\x1b[200~\x1dq\x1b[201~\x1b[F');step=2
  elif step==2 and b'LIVE-501' in output:
   os.write(master,b'z');step=3
 if p.poll() is None: p.kill();p.wait();raise AssertionError((mode,'timeout',output[-2000:]))
 while select.select([master],[],[],0)[0]: output+=os.read(master,65536)
 assert p.returncode==0 and step==(1 if mode=='drop' else 0 if mode=='exit' else 3),(mode,step,output[-2000:])
 assert b'RAW_INJECTION' not in output and b'\x1b]52' not in output,output
 assert output.count(b'output history has a gap')==(1 if mode=='legacy' else 0),(mode,output)
 if mode!='legacy':
  assert output.count(b'\x1b[?1049h')==output.count(b'\x1b[?1049l')==1,output
  screen=output.split(b'\x1b[?1049h')[1].split(b'\x1b[?1049l')[0]
  assert b'\r' not in screen and b'\n' not in screen and b'exclusive session' not in output,output
  if mode not in ('exit','late'):
   role=b'observe only' if mode in ('signal','drop') else b'control'
   assert b'\x1b]2;Janus '+role+b' | mouse: local' in screen,screen
  if mode=='late':
   assert b'\x1b[?2004h' in screen.split(b'LIVE-500')[-1],screen
   assert screen.endswith(b'\x1b[?25l'),screen
  else: assert b'\x1b[?2004l' in output,output
  for n in [1000,1006]: assert b'\x1b[?%dl'%n in output,output
  assert output.rfind(b'\x1b[?25h')<output.rfind(b'\x1b[?1049l'),output
 else: assert b'\x1b[?1049h' not in output,output
 after=termios.tcgetattr(slave)
 for attrs in [before,after]: attrs[3]&=~getattr(termios,'PENDIN',0)
 assert before==after,('termios',mode)
 os.close(master);os.close(slave)
`
    if out,err:=exec.Command("python3","-c",script,exe).CombinedOutput();err!=nil{t.Fatalf("%v\n%s",err,out)}
}
