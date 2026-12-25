package cli

import (
    "context"
    "errors"
    "fmt"
    "io"
    "os"
    "os/signal"
    "regexp"
    "strconv"
    "strings"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/spf13/cobra"
    "golang.org/x/sys/unix"
    "golang.org/x/term"
)
func agentTTY(cmd *cobra.Command)(*os.File,*os.File,bool){
    in,inOK:=cmd.InOrStdin().(*os.File);out,outOK:=cmd.OutOrStdout().(*os.File)
    return in,out,inOK&&outOK&&term.IsTerminal(int(in.Fd()))&&term.IsTerminal(int(out.Fd()))
}
// Poll instead of leaving a goroutine blocked in stdin after remote exit. The
// caller owns stdin; never close it or change its file-status flags.
const terminalReadSize=8192
type agentTerminalInput struct{data []byte;epoch uint64;control bool}
func readTerminal(ctx context.Context,in *os.File,ch chan<- agentTerminalInput,failed chan<- error,client *a2x.Client){
    buffer:=make([]byte,terminalReadSize)
    for ctx.Err()==nil{
        fds:=[]unix.PollFd{{Fd:int32(in.Fd()),Events:unix.POLLIN}}
        count,err:=unix.Poll(fds,100);if err==unix.EINTR{continue};if err!=nil{select{case failed<-err:case <-ctx.Done():};return};if count==0{continue}
        attachment:=client.Attachment();control:=!client.Multiplex()||attachment.Role=="control"
        n,err:=unix.Read(int(in.Fd()),buffer)
        if n>0{data:=append([]byte(nil),buffer[:n]...);select{case ch<-agentTerminalInput{data:data,epoch:attachment.Epoch,control:control}:case <-ctx.Done():return}}
        if err!=nil||n==0{if err==nil{err=io.EOF};select{case failed<-err:case <-ctx.Done():};return}
    }
}
// Query only the modifier mode without changing it. Unsupported terminals time
// out quickly; in that case remote modifyOtherKeys mutations are not forwarded.
// Preserve all unrelated input, including keystrokes typed during the query.
func terminalModifierBaseline(in,out *os.File)(*int,[]byte){
    if _,err:=out.Write([]byte("\x1b[?4m"));err!=nil{return nil,nil}
    response:=regexp.MustCompile(`\x1b\[>4;([0-9]+)m`)
    pending:=[]byte{};deadline:=time.Now().Add(150*time.Millisecond)
    for time.Now().Before(deadline){
        fds:=[]unix.PollFd{{Fd:int32(in.Fd()),Events:unix.POLLIN}}
        n,err:=unix.Poll(fds,10);if err==unix.EINTR{continue};if err!=nil{break};if n==0{continue}
        buffer:=make([]byte,1024);n,err=unix.Read(int(in.Fd()),buffer);if err!=nil||n==0{break};pending=append(pending,buffer[:n]...)
        if match:=response.FindSubmatchIndex(pending);match!=nil{
            value,err:=strconv.Atoi(string(pending[match[2]:match[3]]));if err!=nil{break}
            rest:=append([]byte(nil),pending[:match[0]]...);rest=append(rest,pending[match[1]:]...);return &value,rest
        }
        if len(pending)>8192{break}
    }
    return nil,pending
}
var terminalBaselineModes=[]int{25,9,1000,1001,1002,1003,1004,1005,1006,1007,1015,1016,2004}

// Never infer xterm private save/restore support from TERM. Terminal.app can
// enable focus/mouse reports while ignoring both save/restore and DECRQM.
func terminalInputBaseline(in,out *os.File)(map[int]bool,[]byte){
    baseline:=map[int]bool{};query:=""
    for _,n:=range terminalBaselineModes{query+=fmt.Sprintf("\x1b[?%d$p",n)}
    if _,err:=io.WriteString(out,query);err!=nil{return baseline,nil}
    response:=regexp.MustCompile(`\x1b\[\?([0-9]+);([0-4])\$y`)
    pending:=[]byte{};deadline:=time.Now().Add(150*time.Millisecond)
    for time.Now().Before(deadline){
        fds:=[]unix.PollFd{{Fd:int32(in.Fd()),Events:unix.POLLIN}}
        n,err:=unix.Poll(fds,10);if err==unix.EINTR{continue};if err!=nil{break};if n==0{continue}
        buffer:=make([]byte,1024);n,err=unix.Read(int(in.Fd()),buffer);if err!=nil||n==0{break};pending=append(pending,buffer[:n]...)
        for {match:=response.FindSubmatchIndex(pending);if match==nil{break}
            mode,_:=strconv.Atoi(string(pending[match[2]:match[3]]));value,_:=strconv.Atoi(string(pending[match[4]:match[5]]))
            if (mode==25||terminalInputMode(mode))&&(value==1||value==2){baseline[mode]=value==1}
            pending=append(pending[:match[0]],pending[match[1]:]...)
        }
        if len(pending)>8192{break}
    }
    return baseline,pending
}
func runAgentTerminal(ctx context.Context,client *a2x.Client,in,out *os.File,device string,agentMouse bool,loading ...func())(err error){
    return runAgentTerminalInterval(ctx,client,in,out,device,time.Minute,agentMouse,loading...)
}
func runAgentTerminalInterval(ctx context.Context,client *a2x.Client,in,out *os.File,device string,interval time.Duration,agentMouse bool,loading ...func())(err error){
    mouse:="local";if agentMouse{mouse="agent"}
    return runAgentTerminalMode(ctx,client,in,out,device,interval,agentTerminalPreferences{mouse:mouse},loading...)
}
func runAgentTerminalMode(ctx context.Context,client *a2x.Client,in,out *os.File,device string,interval time.Duration,prefs agentTerminalPreferences,loading ...func())(err error){
    events,err:=client.TerminalEvents();if err!=nil{return err}
    cols,rows,err:=term.GetSize(int(out.Fd()));if err!=nil{return err}
    var view *agentViewport
    var viewTick <-chan time.Time
    var changes <-chan struct{}
    var snapshotFailure <-chan time.Time
    version:=0
    if prefs.viewport&&client.Multiplex()&&cols<=a2x.MaxViewportCols&&rows<=a2x.MaxViewportRows&&os.Getenv("TERM")!="dumb"&&os.Getenv("JANUS_DISABLE_VIEWPORT")!="1"{
        version=1;changes=client.ViewportChanges()
    }
    ctx,cancel:=signal.NotifyContext(ctx,syscall.SIGTERM,syscall.SIGHUP,syscall.SIGINT,syscall.SIGQUIT);defer cancel()
    state,err:=term.MakeRaw(int(in.Fd()));if err!=nil{return err}
    var exitCode *int
    defer func(){
        if err==nil&&exitCode!=nil{
            name:=strings.Join(strings.Fields(safeAgentText(device))," ")
            session:=strings.Join(strings.Fields(safeAgentText(client.ActiveSession()))," ")
            style:=terminal.New(out)
            _,err=fmt.Fprintf(out,"\n[Janus] Session %s ended on %s.\n",style.Success(session),style.Success(name))
        }
    }()
    defer func(){err=errors.Join(err,term.Restore(int(in.Fd()),state))}()
    otherKeys,earlyInput:=terminalModifierBaseline(in,out)
    privateBaseline,privateInput:=terminalInputBaseline(in,out);earlyInput=append(earlyInput,privateInput...)
    modes:=newTerminalModes(out,otherKeys);modes.privateBaseline=privateBaseline
    defer func(){if view==nil{err=errors.Join(err,modes.Restore())}}()
    if err:=modes.setMouse(prefs.mouse=="agent");err!=nil{return err}
    stopOnCancel:=context.AfterFunc(ctx,func(){client.Close()});defer stopOnCancel()
    // Closing the A2X connection also cancels any pending local tool calls.
    defer client.Close()
    resize:=make(chan os.Signal,1);signal.Notify(resize,syscall.SIGWINCH);defer signal.Stop(resize)
    stopLoading:=func(){};if len(loading)>0{stopLoading=loading[0]}else{stopLoading=startAgentLoading(out)};defer stopLoading()
    opened:=make(chan error,1)
    go func(){request,done:=context.WithTimeout(ctx,30*time.Second);defer done();_,noColor:=os.LookupEnv("NO_COLOR");opened<-client.OpenTerminalWithOptions(request,a2x.TerminalOptions{ViewportVersion:version,Cols:cols,Rows:rows,Term:os.Getenv("TERM"),ColorTerm:os.Getenv("COLORTERM"),NoColor:noColor})}()
    input:=make(chan agentTerminalInput,1);failed:=make(chan error,1);readerDone:=make(chan struct{})
    readerStarted:=false
    defer func(){cancel();if readerStarted{<-readerDone}}()
    keys:=agentControlKeys{}
    keyFlush:=time.NewTimer(time.Hour);keyFlush.Stop();defer keyFlush.Stop()
    var keyPacket agentTerminalInput
    controlNotice:=func(){
        mouse:="local";if modes.agentMouse{mouse="agent"};if view!=nil{mouse=view.mouse}
        if !client.Multiplex(){fmt.Fprintf(out,"\x1b]2;Janus mouse: %s | Ctrl-] then m: mouse\a",mouse);return}
        role:="view";if client.CanControl(){role="control"}
        if client.Attachment().ObserveOnly{role="observe only"}
        writeAgentControlNotice(out,role+" | mouse: "+mouse)
    }
    defer func(){if client.Multiplex(){detach,stop:=context.WithTimeout(context.Background(),time.Second);defer stop();_ = client.DetachTerminal(detach)}}()
    output:=agentOutput{gap:func(){fmt.Fprint(out,"\r\n[Janus: output history has a gap; this is not a complete screen. Request a redraw in the agent when controlling.]\r\n")}}
    var warnedGeometry [4]int
    output.geometry=func(cols,rows int){if client.CanControl(){warnedGeometry=[4]int{};return};c,r,e:=term.GetSize(int(out.Fd()));if e==nil&&(c!=cols||r!=rows)&&warnedGeometry!=[4]int{cols,rows,c,r}{fmt.Fprintf(out,"\r\n[Janus: remote terminal is %dx%d; local terminal is %dx%d. Resize your window to match for accurate viewing.]\r\n",cols,rows,c,r);warnedGeometry=[4]int{cols,rows,c,r}}}
    pendingOutput:=[]a2x.TerminalEvent{};pendingBytes:=0
    writeOutput:=func(event a2x.TerminalEvent)error{stopLoading();request,stop:=context.WithTimeout(ctx,5*time.Second);defer stop();return output.event(request,client,event,modes)}
    var transportErr error
    failedWrite:=func(err error){transportErr=err;input=nil;resize=nil;client.Close()}
    // SSH keepalives do not refresh the A2X read deadline. Keep one read-only
    // request in flight at most, without blocking terminal input or output.
    var heartbeat <-chan time.Time
    var heartbeatAck chan error
    // A wheel gesture can produce hundreds of small reads. Allow one managed
    // input RPC at a time, batching subsequent bytes while still draining output.
    var pendingInput agentTerminalInput
    var inputAck chan error
    var sentEpoch uint64
    queueInput:=func(data []byte,epoch uint64){
        if len(data)==0||transportErr!=nil{return}
        if !client.Multiplex(){
            if err:=client.TerminalInputEpoch(data,epoch);err!=nil{failedWrite(err)}
            return
        }
        if pendingInput.epoch!=epoch{pendingInput=agentTerminalInput{epoch:epoch}}
        pendingInput.data=append(pendingInput.data,data...)
    }
    var exitLastSeq uint64
    finish:=func(code int)error{if view==nil&&client.Attachment().ViewportVersion!=1&&client.Multiplex()&&exitLastSeq>output.last{request,stop:=context.WithTimeout(ctx,5*time.Second);defer stop();replay,readErr:=client.ReadTerminal(request,output.last);if readErr!=nil{output.gap()}else if err:=output.replay(replay,modes);err!=nil{return err};if output.last<exitLastSeq{output.gap()}};if code!=0{return fmt.Errorf("remote terminal exited with status %d",code)};return nil}
    for {
        if inputAck==nil&&len(pendingInput.data)>0&&transportErr==nil{
            packet:=pendingInput
            pendingInput=agentTerminalInput{}
            if client.CanControl()&&packet.epoch==client.Attachment().Epoch{
                sentEpoch=packet.epoch
                inputAck=make(chan error,1)
                go func(ack chan<- error){
                    request,stop:=context.WithTimeout(ctx,10*time.Second);defer stop()
                    ack<-client.WriteTerminalInput(request,packet.data,packet.epoch)
                }(inputAck)
            }
        }
        // Backpressure stdin once one read's worth is queued. Never drop or
        // retry bytes: the remote PTY may already have accepted them.
        nextInput:=input
        if len(pendingInput.data)>=terminalReadSize||snapshotFailure!=nil{nextInput=nil}
        var snapshots <-chan viewportResult
        var pages <-chan viewportPage
        if view!=nil{
            view.fetchPage(ctx,client)
            snapshots=view.snapshots;pages=view.pages
            if err:=view.draw(out);err!=nil{return err}
        }
        select {
        case <-changes:
            // Respond immediately after idle. The ticker catches bursts and
            // notifications racing a snapshot without overlapping requests.
            if view!=nil&&time.Since(view.lastPoll)>=time.Second/30{view.poll(ctx,client)}
        case <-viewTick:
            if view.notice!=""&&time.Now().After(view.noticeUntil){view.notice="";view.dirty=true}
            if time.Since(view.lastPoll)>=time.Second/30{view.poll(ctx,client)}
        case result:=<-snapshots:
            if result.err!=nil{
                // An exiting run may disappear just before terminal.exit is
                // delivered. Give that event priority without replaying bytes.
                snapshotFailure=time.After(250*time.Millisecond);continue
            }
            if err:=view.apply(result.screen);err!=nil{return err}
        case <-snapshotFailure:return errors.New("terminal snapshot unavailable")
        case page:=<-pages:
            view.acceptPage(page)
        case <-heartbeat:
            if heartbeatAck==nil&&transportErr==nil{
                heartbeatAck=make(chan error,1)
                go func(ack chan<- error){
                    request,stop:=context.WithTimeout(ctx,30*time.Second);defer stop()
                    ack<-client.Call(request,"agent.info",struct{}{},nil)
                }(heartbeatAck)
            }
        case err:=<-heartbeatAck:
            heartbeatAck=nil
            // Legacy Pi terminals can open without agent.info support.
            if err!=nil&&a2x.SafeErrorCode(err)!=-32601&&transportErr==nil{failedWrite(err)}
        case err:=<-inputAck:
            inputAck=nil
            if err!=nil&&client.CanControl()&&sentEpoch==client.Attachment().Epoch{
                if reason,rejected:=a2x.SessionRejection(err);rejected{err=fmt.Errorf("terminal input rejected: %s",reason)}
                failedWrite(err)
            }
        case err:=<-opened:
            if err!=nil{return err};opened=nil
            ticker:=time.NewTicker(interval);defer ticker.Stop();heartbeat=ticker.C
            keys.legacy=!client.Multiplex()
            if client.Multiplex(){
                stopLoading()
                attachment:=client.Attachment()
                if attachment.ViewportVersion==1{
                    view=&agentViewport{agentTerminalPreferences:prefs,snapshots:make(chan viewportResult,1)}
                    view.resize(cols,rows);keys.viewport=view;keys.baseline=privateBaseline
                    defer func(){err=errors.Join(err,modes.Restore(),view.leave(out,privateBaseline))}()
                    if err:=view.enter(modes);err!=nil{return err}
                    pendingOutput=nil
                    if exitCode==nil{view.poll(ctx,client)}
                    refresh:=time.NewTicker(time.Second/30);defer refresh.Stop();viewTick=refresh.C
                }else{
                    // FirstSeq and OutputGap describe raw replay, not the viewport snapshot.
                    output.start(attachment)
                    if attachment.ObserveOnly{fmt.Fprint(out,"\r\n[Janus: exclusive session — observe only. Ctrl-] q detaches.]\r\n")}
                }
                controlNotice()
            }
            for _,event:=range pendingOutput{if err:=writeOutput(event);err!=nil{return err}};pendingOutput=nil;pendingBytes=0
            if exitCode!=nil{return finish(*exitCode)}
            if len(earlyInput)>0{
                // Track a paste that began during terminal negotiation, even
                // when early input must be discarded on a shared session.
                if client.Multiplex(){keys.feed(earlyInput,false);keys.changeEpoch()}else{
                    data,_:=keys.feed(earlyInput,true)
                    data=append(data,keys.flush(true)...)
                    if len(data)>0{if err:=client.TerminalInput(data);err!=nil{return err}}
                }
            }
            readerStarted=true;inputStream:=input;go func(){defer close(readerDone);readTerminal(ctx,in,inputStream,failed,client)}()
            if c,r,e:=term.GetSize(int(out.Fd()));e==nil{
                if view!=nil{view.resize(c,r);c,r=view.cols,view.rows}
                if client.CanControl(){if err:=client.TerminalResize(c,r);err!=nil{failedWrite(err)}}
            }
        case event:=<-events:
            if event.ControlChanged{if opened!=nil{continue};stopLoading();controlNotice();if client.CanControl(){if c,r,e:=term.GetSize(int(out.Fd()));e==nil{if view!=nil{c,r=view.cols,view.rows};_ = client.TerminalResize(c,r)}};continue}
            if view==nil&&!event.Exit&&!event.ControlChanged&&(len(event.Data)>0||event.Seq>0){
                if opened!=nil&&client.Multiplex(){pendingBytes+=len(event.Data);if pendingBytes>4<<20||len(pendingOutput)>=8192{return errors.New("early terminal output exceeds limit")};pendingOutput=append(pendingOutput,event)}else if err:=writeOutput(event);err!=nil{return err}
            }
            if event.Exit{exitCode=&event.Code;exitLastSeq=event.LastSeq;if opened==nil{return finish(event.Code)}}
        case packet:=<-nextInput:
            if keyPacket.epoch!=packet.epoch{keys.changeEpoch()}
            keyPacket=packet
            wasPrefix:=keys.prefix
            data,actions:=keys.feed(packet.data,packet.control&&packet.epoch==client.Attachment().Epoch&&client.CanControl())
            keyFlush.Stop()
            if keys.legacy&&keys.prefix{keyFlush.Reset(time.Second)}else if len(keys.sequence)>0{keyFlush.Reset(250*time.Millisecond)}
            if !keys.legacy&&keys.prefix&&!wasPrefix{writeAgentControlNotice(out,"local menu")}else if !keys.legacy&&wasPrefix&&!keys.prefix{controlNotice()}
            for _,action:=range actions{
                if action=="mouse"{
                    if view!=nil{
                        switch view.mouse{case "auto":view.mouse="local";case "local":view.mouse="agent";default:view.mouse="auto"}
                        if err:=view.setMouse(modes);err!=nil{return err}
                    }else if err:=modes.setMouse(!modes.agentMouse);err!=nil{return err}
                    controlNotice();continue
                }
                if action=="detach"{return nil}
                request,stop:=context.WithTimeout(ctx,5*time.Second);var actionErr error
                if action=="takeover"{actionErr=client.AcquireTerminal(request,true)}else{actionErr=client.ReleaseTerminal(request)};stop()
                if actionErr!=nil&&view!=nil{view.notice="Control request failed";view.noticeUntil=time.Now().Add(2*time.Second);view.dirty=true;continue}
                if actionErr!=nil{fmt.Fprintf(out,"\r\n[Janus: %s]\r\n",safeAgentText(actionErr.Error()))}
            }
            queueInput(data,packet.epoch)
        case <-keyFlush.C:
            data:=keys.flush(keyPacket.control&&keyPacket.epoch==client.Attachment().Epoch&&client.CanControl())
            queueInput(data,keyPacket.epoch)
        case err:=<-failed:return err
        case <-resize:
            if opened==nil{if c,r,e:=term.GetSize(int(out.Fd()));e==nil{
                if view!=nil{view.resize(c,r);c,r=view.cols,view.rows}
                if client.CanControl(){if err:=client.TerminalResize(c,r);err!=nil{failedWrite(err)}}
            }}
        case <-ctx.Done():return ctx.Err()
        case <-client.Done():
            // Drain already-decoded data/exit before reporting transport closure.
            if version==1&&opened!=nil{
                // Let open commit its negotiated mode before draining a close
                // that arrived in the same transport read as the response.
                if openErr:=<-opened;openErr!=nil{return openErr}
                opened=nil
            }
            if view!=nil||client.Attachment().ViewportVersion==1{
                for{select{case event:=<-events:if event.Exit{exitCode=&event.Code};default:if exitCode!=nil{return finish(*exitCode)};if transportErr!=nil{return transportErr};return client.Err()}}
            }
            if client.Multiplex(){output.start(client.Attachment());for _,event:=range pendingOutput{stopLoading();if err:=output.sizedFrame(event.Seq,event.Data,event.Cols,event.Rows,modes);err!=nil{return err}};pendingOutput=nil}
            for {select{case event:=<-events:if !event.Exit&&!event.ControlChanged&&(len(event.Data)>0||event.Seq>0){stopLoading();if client.Multiplex(){if event.Seq==0{return errors.New("missing terminal output sequence")};if err:=output.sizedFrame(event.Seq,event.Data,event.Cols,event.Rows,modes);err!=nil{return err}}else if _,err:=modes.Write(event.Data);err!=nil{return err}};if event.Exit{exitCode=&event.Code};default:if exitCode!=nil{return finish(*exitCode)};if transportErr!=nil{return transportErr};return client.Err()}}
        }
    }
}
