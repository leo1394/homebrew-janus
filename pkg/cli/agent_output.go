package cli

import (
    "context"
    "encoding/base64"
    "errors"
    "io"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

// Cursor advances only after output was written. Gaps are reported, never
// treated as an accurate terminal screen snapshot.
type agentOutput struct{runID string;last uint64;initialized bool;gap func();geometry func(int,int)}
func(o *agentOutput)start(a a2x.TerminalAttachment){
    if o.initialized{return};o.initialized=true;o.runID=a.RunID
    if a.FirstSeq>0{o.last=a.FirstSeq-1}
    if (a.OutputGap||a.FirstSeq>1)&&o.gap!=nil{o.gap()}
}
func(o *agentOutput)frame(seq uint64,data []byte,out io.Writer)error{
    if seq<=o.last{return nil}
    if seq!=o.last+1&&o.gap!=nil{o.gap()}
    if _,err:=out.Write(data);err!=nil{return err};o.last=seq;return nil
}
func(o *agentOutput)sizedFrame(seq uint64,data []byte,cols,rows int,out io.Writer)error{
    if seq<=o.last{return nil}
    if cols>0&&rows>0&&o.geometry!=nil{o.geometry(cols,rows)}
    return o.frame(seq,data,out)
}
func(o *agentOutput)replay(r a2x.TerminalReplay,out io.Writer)error{
    if o.runID!=""&&r.RunID!=o.runID{return errors.New("OUTPUT_RUN_MISMATCH: reconnect without a cursor")}
    if r.OutputGap&&o.gap!=nil{o.gap()}
    var previous uint64
    for _,frame:=range r.Frames{
        if frame.Seq==0||previous!=0&&frame.Seq<=previous||len(frame.Data)>350000{return errors.New("invalid terminal replay")};previous=frame.Seq
        data,err:=base64.StdEncoding.DecodeString(frame.Data);if err!=nil{return errors.New("invalid terminal replay encoding")}
        if err=o.sizedFrame(frame.Seq,data,frame.Cols,frame.Rows,out);err!=nil{return err}
    };return nil
}
func(o *agentOutput)event(ctx context.Context,c *a2x.Client,e a2x.TerminalEvent,out io.Writer)error{
    if !c.Multiplex(){_,err:=out.Write(e.Data);return err}
    if o.runID!=""&&e.RunID!=o.runID{return errors.New("OUTPUT_RUN_MISMATCH: reconnect without a cursor")}
    if e.Seq==0{return errors.New("multiplex terminal frame has no sequence")}
    if e.Seq>o.last+1{r,err:=c.ReadTerminal(ctx,o.last);if err!=nil{return err};if err=o.replay(r,out);err!=nil{return err}}
    return o.sizedFrame(e.Seq,e.Data,e.Cols,e.Rows,out)
}
