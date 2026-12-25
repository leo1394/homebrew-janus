package a2x

import (
    "context"
    "encoding/json"
    "errors"
)

const MaxViewportCols=400
const MaxViewportRows=160

type ViewportLine struct{
    Index int64
    Text string
}
type TerminalSnapshot struct{
    RunID string
    Seq,BaseSeq uint64
    Full bool
    Cols,Rows,CursorX,CursorY int
    CursorVisible,Alternate,BracketedPaste,ApplicationCursor bool
    FirstLine,NextLine int64
    Lines []ViewportLine
}
type TerminalScrollback struct{
    RunID string
    FirstLine,NextLine int64
    HasMore,Truncated bool
    Lines []ViewportLine
}

// A single outstanding hint is enough. The first full snapshot is requested
// after open, covering even changes received before the attachment was known.
func(c *Client)ViewportChanges()<-chan struct{}{
    c.mu.Lock();defer c.mu.Unlock()
    if c.viewportChanged==nil{c.viewportChanged=make(chan struct{},1)}
    return c.viewportChanged
}
func(c *Client)ViewportSequence()uint64{c.mu.Lock();defer c.mu.Unlock();return c.viewportSeq}
func(c *Client)receiveViewportChange(raw json.RawMessage){
    var hint struct{SessionID,RunID,AttachmentID string;Seq uint64}
    if json.Unmarshal(raw,&hint)!=nil{return}
    c.mu.Lock();defer c.mu.Unlock()
    a:=c.attachment
    if a.ViewportVersion!=1||hint.SessionID!=c.session||hint.AttachmentID!=a.AttachmentID||hint.RunID!=a.RunID||hint.Seq<=c.viewportSeq{return}
    c.viewportSeq=hint.Seq
    select{case c.viewportChanged<-struct{}{}:default:}
}
func(c *Client)viewportCall(ctx context.Context,method string,params map[string]any,result any,run *string)error{
    c.mu.Lock();a,id:=c.attachment,c.session;c.mu.Unlock()
    if a.ViewportVersion!=1||id==""||a.RunID==""||a.AttachmentID==""{return errors.New("no viewport attachment")}
    params["sessionId"]=id;params["attachmentId"]=a.AttachmentID;params["runId"]=a.RunID
    if err:=c.Call(ctx,method,params,result);err!=nil{return err}
    c.mu.Lock();defer c.mu.Unlock()
    if *run!=a.RunID||c.session!=id||c.attachment.RunID!=a.RunID||c.attachment.AttachmentID!=a.AttachmentID{return errors.New("stale viewport response")}
    return nil
}
func(c *Client)Snapshot(ctx context.Context,after *uint64)(TerminalSnapshot,error){
    var out TerminalSnapshot
    params:=map[string]any{}
    if after!=nil{params["afterSeq"]=*after}
    err:=c.viewportCall(ctx,"terminal.snapshot",params,&out,&out.RunID)
    return out,err
}
func(c *Client)Scrollback(ctx context.Context,before int64)(TerminalScrollback,error){
    var out TerminalScrollback
    err:=c.viewportCall(ctx,"terminal.scrollback",map[string]any{"before":before,"limit":100},&out,&out.RunID)
    return out,err
}
