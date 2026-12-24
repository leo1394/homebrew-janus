package cli

import (
    "context"
    "encoding/base64"
    "encoding/json"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/store"
)
func TestAgentTerminalPTYHelper(t *testing.T){
    mode:=os.Getenv("JANUS_PTY_TEST");if mode==""{return}
    left,right:=net.Pipe();client,err:=a2x.New(left,[]a2x.SharedTool{{Tool:a2x.Tool{Name:"approved",InputSchema:json.RawMessage(`{"type":"object"}`)},Call:func(context.Context,a2x.ToolCall)(a2x.ToolResult,error){return a2x.ToolResult{Content:[]a2x.Content{{Type:"text",Text:"local text"}}},nil}}},nil);if err!=nil{t.Fatal(err)};defer client.Close()
    serverDone:=make(chan error,1)
    go func(){
        defer right.Close();dec:=json.NewDecoder(right);enc:=json.NewEncoder(right)
        respond:=func(id json.RawMessage,result any)error{return enc.Encode(map[string]any{"jsonrpc":"2.0","id":id,"result":result})}
        notify:=func(method string,params any)error{return enc.Encode(map[string]any{"jsonrpc":"2.0","method":method,"params":params})}
        resized,input,toolReply:=false,false,false
        var heldInput json.RawMessage
        var heldHeartbeat json.RawMessage
        var scrollData string
        scrollOutput:=func(seq int,text string){
            notify("terminal.data",map[string]any{"sessionId":"s","runId":"r","seq":seq,"data":base64.StdEncoding.EncodeToString([]byte(text))})
        }
        for {var m struct{ID json.RawMessage;Method string;Params json.RawMessage;Result json.RawMessage};if err:=dec.Decode(&m);err!=nil{serverDone<-err;return}
            switch m.Method {
            case "":if strings.Contains(string(m.Result),"local text"){toolReply=true}else{t.Error("tool call did not survive terminal session",string(m.Result))}
            case "initialize":
                caps:=map[string]any{"terminal":true}
                if mode=="scroll"||mode=="heartbeat"{caps["terminalMultiplex"]=map[string]int{"version":1}}
                if err:=respond(m.ID,caps);err!=nil{serverDone<-err;return}
            case "session.open":if err:=respond(m.ID,map[string]string{"sessionId":"s"});err!=nil{serverDone<-err;return}
            case "terminal.open":
                var options a2x.TerminalOptions;json.Unmarshal(m.Params,&options);if options.Term!="xterm-256color"||options.ColorTerm!="truecolor"||!options.NoColor{t.Error("terminal environment not forwarded",options)}
                if mode=="reject"{enc.Encode(map[string]any{"jsonrpc":"2.0","id":m.ID,"error":map[string]any{"code":-32000,"message":"rejected"}});serverDone<-nil;return}
                if mode=="heartbeat"{
                    respond(m.ID,map[string]any{"attachmentId":"a","role":"control","runId":"r","epoch":1,"firstSeq":1})
                    continue
                }
                if mode=="scroll"{
                    respond(m.ID,map[string]any{"attachmentId":"a","role":"control","runId":"r","epoch":1,"firstSeq":1})
                    scrollOutput(1,"SCROLL_READY")
                    continue
                }
                if mode=="eof"||mode=="cancel"{
                    notify("terminal.data",map[string]string{"sessionId":"s","data":base64.StdEncoding.EncodeToString([]byte("\x1b[>4;2m\x1b[>7u\x1b[?1000;1006;1004;2004hEOF_READY"))})
                    respond(m.ID,map[string]any{});if mode=="eof"{serverDone<-nil;return};continue
                }
                // Output before the open response must be consumed, never deadlock.
                notify("terminal.data",map[string]string{"sessionId":"s","data":base64.StdEncoding.EncodeToString([]byte("\x1b[?1000;1006;2004h\x1b[31mREADY\x1b[0m\r\n"))})
                if err:=respond(m.ID,map[string]any{});err!=nil{serverDone<-err;return}
                enc.Encode(map[string]any{"jsonrpc":"2.0","id":"tool-1","method":"clientTool.call","params":map[string]any{"sessionId":"s","name":"approved","arguments":map[string]any{}}})
            case "agent.info":
                if mode!="heartbeat"||heldHeartbeat!=nil||len(m.ID)==0||string(m.Params)!="{}"{t.Error("unexpected or overlapping heartbeat");serverDone<-nil;return}
                if !resized{
                    heldHeartbeat=m.ID
                    scrollOutput(1,"HEARTBEAT_PENDING")
                    continue
                }
                respond(m.ID,struct{}{})
                notify("terminal.exit",map[string]any{"sessionId":"s","runId":"r","lastSeq":1,"code":0})
                serverDone<-nil;return
            case "terminal.resize":
                if len(m.ID)!=0{t.Error("resize is not notification")}
                var p struct{Cols,Rows int};json.Unmarshal(m.Params,&p);if p.Cols==100&&p.Rows==40{resized=true}
                if mode=="scroll"&&resized&&heldInput!=nil{
                    respond(heldInput,struct{}{});heldInput=nil
                }
                if resized&&heldHeartbeat!=nil{
                    respond(heldHeartbeat,struct{}{});heldHeartbeat=nil
                }
            case "terminal.input":
                if mode=="heartbeat"{t.Error("heartbeat injected terminal input")}
                if mode=="scroll"{
                    var p struct{Data,AttachmentID string;Epoch uint64};json.Unmarshal(m.Params,&p)
                    if len(m.ID)==0||heldInput!=nil||p.AttachmentID!="a"||p.Epoch!=1{t.Error("unacknowledged or overlapping terminal input");serverDone<-nil;return}
                    data,_:=base64.StdEncoding.DecodeString(p.Data)
                    scrollData+=string(data)
                    if !resized{
                        // The PTY must render this while the first input is still pending.
                        heldInput=m.ID;scrollOutput(2,"SEND_BURST");continue
                    }
                    respond(m.ID,struct{}{})
                    want:=strings.Repeat("\x1b[<64;49;12M",41)+"\x1b[5~"
                    if !strings.HasPrefix(want,scrollData){t.Error("terminal input reordered or duplicated");serverDone<-nil;return}
                    if scrollData==want{
                        notify("terminal.exit",map[string]any{"sessionId":"s","runId":"r","lastSeq":2,"code":0})
                        serverDone<-nil;return
                    }
                    continue
                }
                if len(m.ID)!=0{t.Error("input is not notification")}
                var p struct{Data string};json.Unmarshal(m.Params,&p);b,_:=base64.StdEncoding.DecodeString(p.Data)
                scrollData+=string(b)
                want:=pasteStart+"中文🙂\n\x1dm"+pasteEnd+"\x03x"
                if !strings.HasPrefix(want,scrollData){t.Error("paste or interrupt changed");serverDone<-nil;return}
                input=scrollData==want
            }
            if resized&&input&&toolReply{notify("terminal.exit",map[string]any{"sessionId":"s","code":0});serverDone<-nil;return}
        }
    }()
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    if err:=client.Initialize(ctx);err!=nil{t.Fatal(err)};if _,err:=client.Open(ctx,"");err!=nil{t.Fatal(err)}
    if mode=="heartbeat"{
        err=runAgentTerminalInterval(ctx,client,os.Stdin,os.Stdout,"Test Agent",50*time.Millisecond,false)
    }else{err=runAgentTerminal(ctx,client,os.Stdin,os.Stdout,"Test Agent",false)}
    if mode=="reject"||mode=="eof"||mode=="cancel"{if err==nil{t.Fatal("rejected open succeeded")}}else if err!=nil{t.Fatal(err)}
    client.Close();if err:=<-serverDone;err!=nil&&err!=io.EOF{t.Fatal(err)}
}
func TestAgentTerminalRawRestoreAndResize(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("python3 is required for PTY integration fixture")}
    executable,err:=os.Executable();if err!=nil{t.Fatal(err)}
    script:=`import os,pty,subprocess,sys,termios,fcntl,struct,select,time,signal
for mode in ['normal','reject','eof','cancel','scroll','heartbeat']:
 master,slave=pty.openpty()
 fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',24,80,0,0))
 before=termios.tcgetattr(slave)
 env=os.environ.copy();env['JANUS_PTY_TEST']=mode;env['TERM']='xterm-256color';env['COLORTERM']='truecolor';env['NO_COLOR']=''
 process=subprocess.Popen([sys.argv[1],'-test.run=^TestAgentTerminalPTYHelper$'],stdin=slave,stdout=slave,stderr=slave,env=env)
 output=b'';sent=False;burstSent=False;queried=False;baseline=False;deadline=time.monotonic()+10
 while process.poll() is None and time.monotonic()<deadline:
  ready,_,_=select.select([master],[],[],0.05)
  if ready: output+=os.read(master,65536)
  if b'\x1b[?4m' in output and not queried:
   os.write(master,b'\x1b[>4;1m');queried=True
  if mode=='normal' and b'\x1b[?2004$p' in output and not baseline:
   os.write(master,b'\x1b[?1000;2$y\x1b[?1006;2$y\x1b[?2004;2$y');baseline=True
  if mode=='cancel' and b'EOF_READY' in output and not sent:
   os.kill(process.pid,signal.SIGTERM);sent=True
  if mode=='heartbeat' and b'HEARTBEAT_PENDING' in output and not sent:
   time.sleep(.15)
   fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',40,100,0,0))
   os.kill(process.pid,signal.SIGWINCH);sent=True
  if mode=='scroll' and b'SCROLL_READY' in output and not sent:
   os.write(master,b'\x1b[<64;49;12M');sent=True
  if mode=='scroll' and b'SEND_BURST' in output and not burstSent:
   for _ in range(40):
    os.write(master,b'\x1b[<64;49;12M');time.sleep(.001)
   os.write(master,b'\x1b[5~')
   fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',40,100,0,0))
   os.kill(process.pid,signal.SIGWINCH)
   burstSent=True
  if mode=='normal' and b'READY' in output and not sent:
   assert b'\x1b[?2004h' in output and b'\x1b[?1000;1006;2004h' not in output,output
   os.write(master,b'\x1dm');sent=True
  if mode=='normal' and b'\x1b[?1006h' in output and not burstSent:
   fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',40,100,0,0))
   os.kill(process.pid,signal.SIGWINCH)
   os.write(master,b'\x1dm\x1b[200~'+'中文🙂\n'.encode()+b'\x1dm\x1b[201~\x03x');burstSent=True
 if process.poll() is None: process.kill();raise AssertionError('PTY test timed out')
 while select.select([master],[],[],0)[0]: output+=os.read(master,65536)
 assert process.returncode==0,(mode,output)
 assert output.count(b'[Janus] Session s ended on Test Agent.\r\n')==(1 if mode in ['normal','scroll','heartbeat'] else 0),(mode,output)
 if mode in ['eof','cancel']:
  assert b'\x1b[>4;1m' in output,('modifier baseline not restored',output)
  assert b'\x1b[<1u' in output,('kitty stack leaked after EOF',output)
  for number in [1000,1006,1004,2004]:
   assert ('\x1b[?%ds'%number).encode() not in output,('unsupported private save emitted',number,output)
  assert b'\x1b[?1000;1006;1004;2004h' not in output,('unqueryable modes enabled',output)
 after=termios.tcgetattr(slave)
 # Darwin sets PENDIN when canonical mode is restored with queued input.
 # It is kernel transient state, not an application raw/echo setting.
 after[3]&=~termios.PENDIN;before[3]&=~termios.PENDIN
 assert after==before,('terminal state not restored',mode,before,after,output)
 if mode=='normal':
  assert b'\x1b[31mREADY\x1b[0m\r\n' in output,output
  assert output.count(b'\x1b[?1000h')==1 and b'\x1b[?1006l' in output and b'\x1b[?2004l' in output,output
 os.close(master);os.close(slave)
`
    command:=exec.Command("python3","-c",script,executable)
    if output,err:=command.CombinedOutput();err!=nil{t.Fatal(string(output),err)}
}

func TestAgentAdapterPTYHelper(t *testing.T){
    kind:=os.Getenv("JANUS_ADAPTER_PTY_TEST");if kind==""{return}
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    r:=&agentFake{infoType:kind,initializeType:kind,mfa:true,nativeTerminalTest:true}
    cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
    cmd.SetIn(os.Stdin);cmd.SetOut(os.Stdout);cmd.SetErr(os.Stderr)
    cmd.SetArgs([]string{"spawn","agent","alice@example.com","--instance","default","--type",kind})
    if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    r.mu.Lock();methods:=strings.Join(r.methods,",");r.mu.Unlock()
    if r.prompts!=1||!strings.Contains(methods,"auth.verify,agent.info,session.open,terminal.open")||strings.Contains(methods,"task.send"){t.Fatal("capability-based terminal dispatch",methods,r.prompts)}
    rows,err:=s.List();if err!=nil||len(rows)!=1||rows[0].DeviceType()!=kind||rows[0].LastSession!="s1"{t.Fatal(rows,err)}
}
func TestAgentAdaptersUseSharedPTY(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("python3 required for PTY fixture")}
    executable,err:=os.Executable();if err!=nil{t.Fatal(err)}
    script:=`import os,pty,subprocess,sys,termios,fcntl,struct,select,time
for kind in ['pi','opencode','claude-code','codex','deployment-adapter']:
 master,slave=pty.openpty()
 fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack('HHHH',24,80,0,0))
 before=termios.tcgetattr(slave)
 env=os.environ.copy();env['JANUS_ADAPTER_PTY_TEST']=kind;env['TERM']='xterm-256color'
 env.pop('NO_COLOR',None)
 p=subprocess.Popen([sys.argv[1],'-test.run=^TestAgentAdapterPTYHelper$'],stdin=slave,stdout=slave,stderr=slave,env=env)
 output=b'';deadline=time.monotonic()+15
 while p.poll() is None and time.monotonic()<deadline:
  if select.select([master],[],[],0.05)[0]: output+=os.read(master,65536)
 if p.poll() is None: p.kill();p.wait();raise AssertionError(('timeout',kind,output))
 while select.select([master],[],[],0)[0]: output+=os.read(master,65536)
 assert p.returncode==0,(kind,output)
 assert b'ADAPTER_TUI_READY' in output,(kind,output)
 summary=b'[Janus] Session \x1b[1;32ms1\x1b[0m ended on \x1b[1;32malice@example.com\x1b[0m.\r\n'
 assert output.count(summary)==1,(kind,output)
 assert output.index(b'ADAPTER_TUI_READY')<output.index(summary),(kind,output)
 assert b'machine tasks only' not in output,(kind,output)
 after=termios.tcgetattr(slave)
 after[3]&=~getattr(termios,'PENDIN',0);before[3]&=~getattr(termios,'PENDIN',0)
 assert after==before,('termios not restored',kind)
 os.close(master);os.close(slave)
`
    command:=exec.Command("python3","-c",script,executable)
    if output,err:=command.CombinedOutput();err!=nil{t.Fatalf("%v\n%s",err,output)}
}
