package cli

import (
    "context"
    "errors"
    "fmt"
    "io"
    "regexp"
    "slices"
    "strconv"
    "strings"
    "time"
    "unicode"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/rivo/uniseg"
)

type agentTerminalPreferences struct{mouse string;viewport,history bool}
func terminalPreferences(info deviceprofile.AgentInfo,mouse string)agentTerminalPreferences{
    m:=info.Capabilities.TerminalMultiplex
    return agentTerminalPreferences{mouse:mouse,history:slices.Contains(info.Methods,"session.history"),
        viewport:m!=nil&&m.ViewportVersion==1&&slices.Contains(info.Methods,"terminal.snapshot")&&slices.Contains(info.Methods,"terminal.scrollback")}
}

type viewportResult struct{screen a2x.TerminalSnapshot;err error}
type agentViewport struct{
    agentTerminalPreferences
    cols,rows int
    screen a2x.TerminalSnapshot
    grid,painted []string
    scroll *viewportHistory
    snapshots chan viewportResult
    pages chan viewportPage
    waiting,refresh,dirty bool
    lastPoll time.Time
    notice string
    noticeUntil time.Time
}

func(v *agentViewport)poll(ctx context.Context,c *a2x.Client){
    if v.waiting{return}
    if !v.refresh&&v.grid!=nil&&c.ViewportSequence()<=v.screen.Seq&&time.Since(v.lastPoll)<3*time.Second{return}
    v.waiting=true;v.lastPoll=time.Now()
    var after *uint64
    if v.grid!=nil&&!v.refresh{seq:=v.screen.Seq;after=&seq}
    go func(){
        request,stop:=context.WithTimeout(ctx,15*time.Second);defer stop()
        s,err:=c.Snapshot(request,after)
        v.snapshots<-viewportResult{s,err}
    }()
}
func(v *agentViewport)apply(s a2x.TerminalSnapshot)error{
    v.waiting=false
    if s.Cols<1||s.Cols>a2x.MaxViewportCols||s.Rows<1||s.Rows>a2x.MaxViewportRows||
        s.FirstLine<1||s.NextLine<s.FirstLine||len(s.Lines)>s.Rows||s.Seq<v.screen.Seq||
        (v.grid!=nil&&s.RunID!=v.screen.RunID){return errors.New("invalid terminal snapshot")}
    if s.Full&&len(s.Lines)!=s.Rows{return errors.New("incomplete terminal snapshot")}
    if !s.Full{
        if v.refresh||v.grid==nil{return errors.New("expected full terminal snapshot")}
        if s.BaseSeq!=v.screen.Seq||s.Alternate!=v.screen.Alternate||s.Cols!=v.screen.Cols||s.Rows!=v.screen.Rows{
            v.refresh=true;return nil
        }
    }
    next:=make([]string,s.Rows)
    if !s.Full{copy(next,v.grid)}
    var seen [a2x.MaxViewportRows]bool
    for _,line:=range s.Lines{
        if line.Index<0||line.Index>=int64(s.Rows)||seen[line.Index]{return errors.New("invalid terminal row")}
        seen[line.Index]=true
        next[line.Index]=line.Text
    }
    size:=0;for _,line:=range next{size+=len(line)}
    if size>4<<20{return errors.New("terminal snapshot exceeds limit")}
    if v.scroll!=nil&&(s.Cols!=v.screen.Cols||s.Rows!=v.screen.Rows||s.NextLine<v.screen.NextLine||
        s.FirstLine>v.screen.FirstLine&&s.FirstLine==s.NextLine){
        // Never switch from browsing to live input on a remote event.
        v.scroll=&viewportHistory{color:v.scroll.color,frozen:next,seq:s.Seq,offset:1,done:true,status:"history reset"}
        v.dirty=true
    }
    if v.grid==nil||s.Seq!=v.screen.Seq||s.Full||len(s.Lines)>0{v.dirty=true}
    s.Lines=nil;v.grid=next;v.screen=s;v.refresh=false
    return nil
}

// Reconstruct only numeric SGR and printable graphemes. Never write a remote
// row verbatim, even when the server advertised sanitized UTF-8.
var viewportSGR=regexp.MustCompile("^\x1b\\[[0-9;:]{0,96}m")
func viewportText(text string,width int)string{
    var out strings.Builder
    for len(text)>0{
        if text[0]==27{
            if sgr:=viewportSGR.FindString(text);sgr!=""{out.WriteString(sgr);text=text[len(sgr):];continue}
            text=text[1:];continue
        }
        part,_,_:=strings.Cut(text,"\x1b")
        text=text[len(part):]
        g:=uniseg.NewGraphemes(part)
        for g.Next(){
            if g.Width()>width{return out.String()}
            chunk:=g.Str()
            if strings.IndexFunc(chunk,unicode.IsControl)>=0{continue}
            width-=g.Width();out.WriteString(chunk)
        }
    }
    return out.String()
}

func(v *agentViewport)enter(m *terminalModes)error{
    if err:=m.emit("\x1b[22;2t\x1b[?1049h\x1b[?25l\x1b[0m\x1b[2J");err!=nil{return err}
    return v.setMouse(m)
}
func(v *agentViewport)setMouse(m *terminalModes)error{
    // Capture wheel gestures locally in auto. Explicit local leaves selection
    // to the host. Always frame paste locally, even for a non-paste-aware PTY.
    for _,mode:=range []int{1000,1006,1007,2004}{
        if !m.saved[mode]{m.saved[mode]=true;m.order=append(m.order,mode)}
        final:="l"
        if mode==2004||mode!=1007&&v.mouse!="local"{final="h"}
        if err:=m.emit(fmt.Sprintf("\x1b[?%d%s",mode,final));err!=nil{return err}
    }
    return m.out.Flush()
}
func(v *agentViewport)leave(out io.Writer,baseline map[int]bool)error{
    cursor:="\x1b[?25h"
    if visible,known:=baseline[25];known&&!visible{cursor="\x1b[?25l"}
    _,err:=io.WriteString(out,"\x1b[0m"+cursor+"\x1b[?1049l\x1b[23;2t")
    return err
}
func(v *agentViewport)resize(cols,rows int){
    v.cols=max(1,min(cols,a2x.MaxViewportCols));v.rows=max(1,min(rows,a2x.MaxViewportRows))
    v.painted=nil;v.dirty=true
}
func(v *agentViewport)draw(out io.Writer)error{
    if !v.dirty{return nil}
    v.dirty=false
    var buf strings.Builder
    buf.WriteString("\x1b[?25l")
    if v.painted==nil{buf.WriteString("\x1b[2J");v.painted=make([]string,v.rows)}
    for i:=0;i<v.rows;i++{
        line:=""
        if v.scroll!=nil{line=v.scroll.line(i,v.rows,v.screen.Seq)}else if i==v.rows-1&&v.notice!=""{line=v.notice}else if i<len(v.grid){line=v.grid[i]}
        if v.painted[i]==line{continue}
        v.painted[i]=line
        fmt.Fprintf(&buf,"\x1b[%d;1H\x1b[0m\x1b[2K%s\x1b[0m",i+1,viewportText(line,v.cols))
    }
    s:=v.screen
    if v.scroll==nil&&s.CursorVisible&&s.CursorX>=0&&s.CursorY>=0&&s.CursorX<min(s.Cols,v.cols)&&s.CursorY<min(s.Rows,v.rows){
        fmt.Fprintf(&buf,"\x1b[%d;%dH\x1b[?25h",s.CursorY+1,s.CursorX+1)
    }
    _,err:=io.WriteString(out,buf.String());return err
}

func(v *agentViewport)navigate(key string)bool{
    switch key{
    case "\x1b[5~":v.move(max(1,v.rows-2));return true
    case "\x1b[6~":v.move(-max(1,v.rows-2));return true
    case "\x1b[F","\x1bOF","\x1b[4~","\x1b[8~":
        if v.scroll==nil{return false}
        v.followLive();return true
    }
    button:=-1
    if strings.HasPrefix(key,"\x1b[<"){
        if key[len(key)-1]=='M'{
            raw,_,ok:=strings.Cut(key[3:],";")
            if b,e:=strconv.Atoi(raw);ok&&e==nil{button=b}
        }
    }else if strings.HasPrefix(key,"\x1b[M")&&len(key)==6{button=int(key[3])-32}else{return false}
    if v.mouse=="agent"&&v.scroll==nil{return false}
    if v.mouse!="local"{
        switch button &^ 28{case 64:v.move(3);case 65:v.move(-3)}
    }
    return true
}
