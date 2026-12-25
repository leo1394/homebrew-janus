package cli

import (
    "context"
    "fmt"
    "os"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

const viewportHistoryLines=20000
const viewportHistoryBytes=8<<20

// The live grid keeps advancing behind this frozen tail. Append older rows
// newest-first so paging never moves an existing line or copies the cache.
type viewportHistory struct{
    frozen,older []string
    seq uint64
    before int64
    next,offset,bytes int
    native,done,truncated,color bool
    status string
}
type viewportPage struct{
    anchor *viewportHistory
    rows a2x.TerminalScrollback
    messages historyResult
    err error
}
func(h *viewportHistory)muted(s string)string{
    if !h.color{return s}
    return historyMuted+s+historyReset
}
func(h *viewportHistory)line(y,rows int,seq uint64)string{
    if y==rows-1{
        offset:=min(h.offset,len(h.older))
        status:=fmt.Sprintf("↑ %d  ·  End ↓",offset)
        if seq>h.seq{status+="  ·  new output"}
        // Background prefetch shouldn't change the footer while reading.
        if offset==len(h.older){
            if h.status!=""{status+="  ·  "+h.status}
            if h.truncated{status+="  ·  earlier rows lost"}
        }
        return h.muted(status)
    }
    i:=y-min(h.offset,len(h.older))
    if i<0{return h.older[-i-1]}
    if i<len(h.frozen){return h.frozen[i]}
    return ""
}
func(v *agentViewport)move(n int){
    if v.scroll==nil{
        if n<=0||v.grid==nil{return}
        _,noColor:=os.LookupEnv("NO_COLOR")
        v.scroll=&viewportHistory{color:!noColor,frozen:v.grid,seq:v.screen.Seq,before:v.screen.NextLine,
            native:v.screen.FirstLine==v.screen.NextLine,truncated:v.screen.FirstLine>1}
    }
    h:=v.scroll;v.dirty=true
    // Reverse from what was actually visible, ignoring any gestures still
    // waiting on a page. Late responses are discarded by the anchor check.
    if n<0{h.offset=min(h.offset,len(h.older))}
    h.offset=min(viewportHistoryLines,h.offset+n)
    if h.done{h.offset=min(h.offset,max(1,len(h.older)))}
    if h.offset<=0{v.followLive()}
}
func(v *agentViewport)followLive(){
    v.scroll=nil;v.dirty=true
    v.notice=""
}
func(v *agentViewport)fetchPage(ctx context.Context,c *a2x.Client){
    h:=v.scroll
    if h==nil||h.done||v.pages!=nil||h.offset+50<len(h.older){return}
    if h.native&&!v.history{h.status="message history unavailable";h.done=true;v.dirty=true;return}
    h.status="loading";v.dirty=true
    v.pages=make(chan viewportPage,1)
    go func(result chan<- viewportPage){
        request,stop:=context.WithTimeout(ctx,20*time.Second);defer stop()
        page:=viewportPage{anchor:h}
        if h.native{
            params:=map[string]any{"sessionId":c.ActiveSession()}
            if h.next>0{params["before"]=h.next}
            page.err=c.Call(request,"session.history",params,&page.messages)
        }else{
            page.rows,page.err=c.Scrollback(request,h.before)
        }
        result<-page
    }(v.pages)
}
func(h *viewportHistory)add(s string)bool{
    if len(h.older)>=viewportHistoryLines||h.bytes+len(s)>viewportHistoryBytes{
        h.done=true;h.status="local history limit";return false
    }
    h.older=append(h.older,strings.Clone(s));h.bytes+=len(s)
    return true
}
func(v *agentViewport)acceptPage(p viewportPage){
    v.pages=nil
    h:=v.scroll
    if h==nil||p.anchor!=h{return}
    v.dirty=true
    defer func(){if h.done{h.offset=min(h.offset,max(1,len(h.older)))}}()
    if p.err!=nil{h.done=true;h.status="history request failed";return}
    if h.native{h.messages(p.messages,v.cols);return}
    r:=p.rows
    h.done=true;h.status="invalid history page"
    if r.RunID!=v.screen.RunID||r.FirstLine<1||r.NextLine<h.before||len(r.Lines)>100{return}
    before:=h.before
    for i:=len(r.Lines)-1;i>=0;i--{
        before--
        if r.Lines[i].Index!=before||before<r.FirstLine{return}
    }
    if r.HasMore&&(len(r.Lines)==0||before<=r.FirstLine){return}
    if !r.HasMore&&before>r.FirstLine{return}
    h.truncated=h.truncated||r.Truncated||before<r.FirstLine
    for i:=len(r.Lines)-1;i>=0;i--{if !h.add(r.Lines[i].Text){return}}
    h.done=false;h.status="";h.before=before;h.native=!r.HasMore
}
func(h *viewportHistory)messages(page historyResult,width int){
    next:=0;if page.Next!=nil{next=*page.Next}
    if page.Messages==nil||next<0||next>100000||next>0&&(len(page.Messages)==0||h.next>0&&next>=h.next){
        h.done=true;h.status="invalid message history";return
    }
    if len(page.Messages)==0{h.status="empty message history";h.done=true;return}
    if h.next==0&&!h.add(h.muted("  ── terminal")){return}
    for i:=len(page.Messages)-1;i>=0;i--{
        m:=page.Messages[i]
        if !h.addMessage(m.Role,m.Text,width,h.color){return}
    }
    h.next=next;h.done=next==0;h.status=""
    if h.done{h.status="start of messages"}
}
