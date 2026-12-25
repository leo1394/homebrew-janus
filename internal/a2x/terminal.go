package a2x

import (
    "context"
    "encoding/base64"
    "encoding/json"
    "errors"
)

type TerminalMultiplex struct { ExclusiveRecoveryVersion int `json:"exclusiveRecoveryVersion,omitempty"`; ExclusiveSession bool `json:"exclusiveSession,omitempty"`; ReadinessVersion int `json:"readinessVersion,omitempty"`; Version int `json:"version"`; GeometryVersion int `json:"geometryVersion,omitempty"`; TakeoverPolicy string `json:"takeoverPolicy,omitempty"` }
type Capabilities struct { TerminalMultiplex *TerminalMultiplex `json:"terminalMultiplex,omitempty"`; Type string `json:"type"`; Terminal bool `json:"terminal"`; MFARequired bool `json:"mfaRequired"` }
type TerminalOptions struct { ViewportVersion int `json:"viewportVersion,omitempty"`; RunID string `json:"runId,omitempty"`; Mode string `json:"mode,omitempty"`; AfterSeq *uint64 `json:"afterSeq,omitempty"`; SessionID string `json:"sessionId"`; Cols int `json:"cols"`; Rows int `json:"rows"`; Term string `json:"term,omitempty"`; ColorTerm string `json:"colorTerm,omitempty"`; NoColor bool `json:"noColor"` }
type TerminalEvent struct { Ready bool; Cols int; Rows int; RunID string; Data []byte; Exit bool; Code int; Seq uint64; LastSeq uint64; ControlChanged bool; Epoch uint64; ControllerAttachmentID string; SessionID string }
type TerminalAttachment struct { ViewportVersion int `json:"viewportVersion,omitempty"`; ObserveOnly bool `json:"observeOnly,omitempty"`; Ready bool `json:"ready"`; Cols int `json:"cols,omitempty"`; Rows int `json:"rows,omitempty"`; RunID string `json:"runId"`; AttachmentID string `json:"attachmentId"`; Role string `json:"role"`; Epoch uint64 `json:"epoch"`; FirstSeq uint64 `json:"firstSeq"`; LastSeq uint64 `json:"lastSeq"`; OutputGap bool `json:"outputGap"` }
func(c *Client) Multiplex()bool {caps:=c.Capabilities();return caps.TerminalMultiplex!=nil&&caps.TerminalMultiplex.Version==1}
func(c *Client) Attachment()TerminalAttachment{c.mu.Lock();defer c.mu.Unlock();return c.attachment}
func(c *Client) CanControl()bool{if !c.Multiplex(){return true};return c.Attachment().Role=="control"}

func (c *Client) Capabilities() Capabilities {c.mu.Lock();defer c.mu.Unlock();return c.capabilities}
func (c *Client) Verify(ctx context.Context,code string)error{
    if err:=c.Call(ctx,"auth.verify",map[string]string{"code":code},nil);err!=nil{return errors.New("MFA verification failed")}
    return nil
}
// Enable delivery before terminal.open: servers may emit data before its reply.
func (c *Client) TerminalEvents() (<-chan TerminalEvent,error){
    c.mu.Lock();defer c.mu.Unlock()
    if !c.capabilities.Terminal{return nil,errors.New("server does not support native terminal UI; upgrade Agenux")}
    if c.session==""{return nil,errors.New("no active session")}
    if c.terminal==nil{c.terminal=make(chan TerminalEvent,256)}
    return c.terminal,nil
}
func (c *Client) OpenTerminal(ctx context.Context,cols,rows int)error{
    return c.OpenTerminalWithOptions(ctx,TerminalOptions{Cols:cols,Rows:rows})
}
func (c *Client) OpenTerminalWithOptions(ctx context.Context,options TerminalOptions)error{
    c.mu.Lock();options.SessionID=c.session;c.mu.Unlock()
    if options.Cols<1||options.Rows<1{return errors.New("invalid terminal size")}
    if !c.Multiplex()||options.Cols>MaxViewportCols||options.Rows>MaxViewportRows{options.ViewportVersion=0}
    if !c.Multiplex(){options.Mode="";options.AfterSeq=nil;options.RunID="";return c.Call(ctx,"terminal.open",options,nil)}
    if options.Mode==""{options.Mode="control"};if options.Mode!="view"&&options.Mode!="control"{return errors.New("invalid terminal mode")}
    if options.AfterSeq!=nil&&*options.AfterSeq>0&&options.RunID==""{return errors.New("terminal resume cursor requires runId")}
    c.mu.Lock();c.terminalOpening=true;c.mu.Unlock()
    defer func(){c.mu.Lock();c.terminalOpening=false;c.mu.Unlock()}()
    var result TerminalAttachment
    if err:=c.Call(ctx,"terminal.open",options,&result);err!=nil{return err}
    if result.AttachmentID==""||(result.Role!="view"&&result.Role!="control"){return errors.New("invalid terminal attachment")}
    c.mu.Lock();defer c.mu.Unlock()
    if result.ViewportVersion!=1||options.ViewportVersion!=1{result.ViewportVersion=0}
    if result.ViewportVersion==1&&result.RunID==""{return errors.New("missing viewport runId")}
    c.viewportSeq=0
    if c.controlRunID==result.RunID&&c.controlEpoch>=result.Epoch&&c.controlEpoch>0{result.Epoch=c.controlEpoch;result.Role="view";if c.controllerID==result.AttachmentID{result.Role="control"}}
    if c.capabilities.TerminalMultiplex.ReadinessVersion==1{result.Ready=result.Ready||c.terminalReadyRuns[options.SessionID+"\x00"+result.RunID]}else{result.Ready=false}
    c.attachment=result;c.signalTerminalReadyLocked();return nil
}
func (c *Client) TerminalInput(data []byte)error{return c.TerminalInputEpoch(data,c.Attachment().Epoch)}
func (c *Client) TerminalInputEpoch(data []byte,epoch uint64)error{
    params,err:=c.terminalInputParams(data,epoch);if err!=nil{return err}
    return c.Notify("terminal.input",params)
}
func (c *Client) WriteTerminalInput(ctx context.Context,data []byte,epoch uint64)error{
    params,err:=c.terminalInputParams(data,epoch);if err!=nil{return err}
    return c.Call(ctx,"terminal.input",params,nil)
}
func (c *Client) terminalInputParams(data []byte,epoch uint64)(map[string]any,error){
    c.mu.Lock();id:=c.session;c.mu.Unlock()
    params:=map[string]any{"sessionId":id,"data":base64.StdEncoding.EncodeToString(data)}
    if c.Multiplex(){a:=c.Attachment();if a.Role!="control"{return nil,errors.New("READ_ONLY_ATTACHMENT")};if a.Epoch!=epoch{return nil,errors.New("STALE_CONTROL")};params["attachmentId"]=a.AttachmentID;params["epoch"]=epoch}
    return params,nil
}
func (c *Client) TerminalResize(cols,rows int)error{
    c.mu.Lock();id:=c.session;c.mu.Unlock()
    if cols<1||rows<1{return errors.New("invalid terminal size")}
    params:=map[string]any{"sessionId":id,"cols":cols,"rows":rows}
    if c.Multiplex(){a:=c.Attachment();if a.Role!="control"{return errors.New("READ_ONLY_ATTACHMENT")};params["attachmentId"]=a.AttachmentID;params["epoch"]=a.Epoch}
    return c.Notify("terminal.resize",params)
}
func (c *Client) receiveTerminal(m message)error{
    var params struct{Cols int `json:"cols"`;Rows int `json:"rows"`;RunID string `json:"runId"`;SessionID string `json:"sessionId"`;Data string `json:"data"`;Code *int `json:"code"`;Seq uint64 `json:"seq"`;LastSeq uint64 `json:"lastSeq"`;Epoch uint64 `json:"epoch"`;ControllerAttachmentID string `json:"controllerAttachmentId"`}
    if json.Unmarshal(m.Params,&params)!=nil{return errors.New("invalid terminal event")}
    c.mu.Lock();session,ch:=c.session,c.terminal;c.mu.Unlock()
    if session==""||session!=params.SessionID{return nil}
    if m.Method=="terminal.ready" {
        c.mu.Lock()
        if c.capabilities.TerminalMultiplex==nil||c.capabilities.TerminalMultiplex.ReadinessVersion!=1||params.RunID==""{c.mu.Unlock();return nil}
        if !c.terminalOpening&&c.attachment.RunID!=""&&c.attachment.RunID!=params.RunID{c.mu.Unlock();return nil}
        key:=session+"\x00"+params.RunID
        if c.terminalReadyRuns==nil{c.terminalReadyRuns=map[string]bool{}}
        if len(c.terminalReadyRuns)>=128&&!c.terminalReadyRuns[key]{c.mu.Unlock();return errors.New("too many terminal readiness runs")}
        c.terminalReadyRuns[key]=true
        if c.attachment.RunID==params.RunID{c.attachment.Ready=true}
        c.signalTerminalReadyLocked();c.mu.Unlock()
        if ch!=nil{select{case ch<-TerminalEvent{Ready:true,SessionID:session,RunID:params.RunID}:case <-c.ctx.Done():return c.ctx.Err();default:return errors.New("terminal event queue full")}}
        return nil
    }
    if ch==nil{return nil}
    event:=TerminalEvent{Cols:params.Cols,Rows:params.Rows,RunID:params.RunID,SessionID:params.SessionID,Seq:params.Seq,LastSeq:params.LastSeq}
    if m.Method=="terminal.control.changed"{
        c.mu.Lock()
        if c.attachment.RunID!=""&&params.RunID!=c.attachment.RunID{c.mu.Unlock();return nil}
        if params.Epoch<c.controlEpoch{c.mu.Unlock();return nil}
        c.controlEpoch=params.Epoch;c.controllerID=params.ControllerAttachmentID;c.controlRunID=params.RunID
        if c.attachment.AttachmentID!=""&&params.Epoch>=c.attachment.Epoch{c.attachment.Epoch=params.Epoch;c.attachment.Role="view";if c.attachment.AttachmentID==params.ControllerAttachmentID{c.attachment.Role="control"}}
        c.mu.Unlock();event.ControlChanged=true;event.Epoch=params.Epoch;event.ControllerAttachmentID=params.ControllerAttachmentID
    } else
    if m.Method=="terminal.exit" {
        if params.Code==nil{return errors.New("terminal exit code missing")}
        c.mu.Lock()
        if c.attachment.RunID!=""&&params.RunID!=""&&params.RunID!=c.attachment.RunID{c.mu.Unlock();return nil}
        c.controlEpoch=0;c.controllerID="";c.controlRunID="";c.attachment.Role="view";c.attachment.Epoch=0;c.mu.Unlock()
        event.Exit=true;event.Code=*params.Code
    } else {
        if len(params.Data)>350000{return errors.New("terminal data frame too large")}
        data,err:=base64.StdEncoding.DecodeString(params.Data);if err!=nil{return errors.New("invalid terminal base64")};event.Data=data
    }
    // Preserve a decoded exit even when a concurrent final write closes the
    // transport. The terminal loop drains this event before reporting EOF.
    if event.Exit{select{case ch<-event:return nil;default:}}
    select{case ch<-event:return nil;case <-c.ctx.Done():return c.ctx.Err();default:return errors.New("terminal event queue full; reconnect to resynchronize output")}
}
func (c *Client) Done() <-chan struct{} {return c.done}
func (c *Client) Err()error{c.mu.Lock();defer c.mu.Unlock();return c.err}

func(c *Client) ValidateTerminalTakeover()error{
    if c.Attachment().ObserveOnly{return errors.New("SESSION_OBSERVE_ONLY")};caps:=c.Capabilities();if caps.TerminalMultiplex==nil{return errors.New("terminal multiplex is unavailable")}
    switch caps.TerminalMultiplex.TakeoverPolicy{case "","direct":return nil;case "approval":return errors.New("approval-based terminal takeover is not supported by this client");default:return errors.New("unsupported terminal takeover policy")}
}
// The caller must obtain explicit user intent before takeover=true.
func(c *Client) AcquireTerminal(ctx context.Context,takeover bool)error{
    if !c.Multiplex(){return errors.New("terminal multiplex is unavailable")}
    if c.Attachment().ObserveOnly{return errors.New("SESSION_OBSERVE_ONLY")};if takeover{if err:=c.ValidateTerminalTakeover();err!=nil{return err}}
    a:=c.Attachment();c.mu.Lock();id:=c.session;c.mu.Unlock()
    if a.AttachmentID==""{return errors.New("no terminal attachment")}
    var result TerminalAttachment
    if err:=c.Call(ctx,"terminal.control.acquire",map[string]any{"sessionId":id,"attachmentId":a.AttachmentID,"expectedEpoch":a.Epoch,"takeover":takeover},&result);err!=nil{return err}
    c.mu.Lock();defer c.mu.Unlock();if result.AttachmentID!=a.AttachmentID||(result.Role!="control"&&result.Role!="view"){return errors.New("invalid control response")}
    if result.Epoch>=c.attachment.Epoch{c.attachment.Role=result.Role;c.attachment.Epoch=result.Epoch;c.attachment.Cols=result.Cols;c.attachment.Rows=result.Rows};return nil
}
func(c *Client) ReleaseTerminal(ctx context.Context)error{
    if !c.Multiplex(){return errors.New("terminal multiplex is unavailable")}
    a:=c.Attachment();c.mu.Lock();id:=c.session;c.mu.Unlock()
    return c.Call(ctx,"terminal.control.release",map[string]any{"sessionId":id,"attachmentId":a.AttachmentID,"epoch":a.Epoch},nil)
}
func(c *Client) DetachTerminal(ctx context.Context)error{
    if !c.Multiplex(){return nil};a:=c.Attachment();if a.AttachmentID==""{return nil}
    c.mu.Lock();id:=c.session;c.mu.Unlock()
    return c.Call(ctx,"terminal.detach",map[string]string{"sessionId":id,"attachmentId":a.AttachmentID},nil)
}

type TerminalFrame struct { Cols int `json:"cols,omitempty"`; Rows int `json:"rows,omitempty"`; Seq uint64 `json:"seq"`; Data string `json:"data"` }
type TerminalReplay struct { RunID string `json:"runId"`; Frames []TerminalFrame `json:"frames"`; FirstSeq uint64 `json:"firstSeq"`; LastSeq uint64 `json:"lastSeq"`; OutputGap bool `json:"outputGap"` }
func(c *Client) ReadTerminal(ctx context.Context,after uint64)(TerminalReplay,error){
    var result TerminalReplay
    if !c.Multiplex(){return result,errors.New("terminal multiplex is unavailable")}
    a:=c.Attachment();c.mu.Lock();id:=c.session;c.mu.Unlock()
    err:=c.Call(ctx,"terminal.read",map[string]any{"sessionId":id,"attachmentId":a.AttachmentID,"afterSeq":after},&result)
    if len(result.Frames)>8192{return TerminalReplay{},errors.New("terminal replay exceeds limit")}
    return result,err
}

func(c *Client)signalTerminalReadyLocked(){
    if c.terminalReadyChanged!=nil{close(c.terminalReadyChanged)}
    c.terminalReadyChanged=make(chan struct{})
}
// Application session_start, not proof that a model request was accepted.
func(c *Client)WaitTerminalReady(ctx context.Context)error{
    for{
        c.mu.Lock()
        if c.capabilities.TerminalMultiplex==nil||c.capabilities.TerminalMultiplex.ReadinessVersion!=1{c.mu.Unlock();return errors.New("terminal readiness is not advertised")}
        if c.attachment.RunID!=""&&c.attachment.Ready{c.mu.Unlock();return nil}
        if c.terminalReadyChanged==nil{c.terminalReadyChanged=make(chan struct{})};changed:=c.terminalReadyChanged;c.mu.Unlock()
        select{case <-ctx.Done():return ctx.Err();case <-c.Done():return errors.New("terminal disconnected before ready");case <-changed:}
    }
}
