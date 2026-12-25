package cli

import (
    "bytes"
    "encoding/json"
    "os"
    "strconv"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
)

func TestAgentViewportNegotiation(t *testing.T){
    var info deviceprofile.AgentInfo
    if err:=json.Unmarshal([]byte("{\"capabilities\":{\"terminalMultiplex\":{\"viewportVersion\":1}},\"methods\":[\"terminal.snapshot\",\"terminal.scrollback\",\"session.history\"]}"),&info);err!=nil{t.Fatal(err)}
    if p:=terminalPreferences(info,"auto");!p.viewport||!p.history{t.Fatal(p)}
    info.Methods=info.Methods[:1]
    if p:=terminalPreferences(info,"auto");p.viewport||p.history{t.Fatal(p)}
    info.Methods=append(info.Methods,"terminal.scrollback")
    info.Capabilities.TerminalMultiplex.ViewportVersion=2
    if terminalPreferences(info,"auto").viewport{t.Fatal("unknown viewport enabled")}
}
func sampleViewport(t *testing.T)*agentViewport{
    t.Helper()
    v:=&agentViewport{agentTerminalPreferences:agentTerminalPreferences{mouse:"auto",history:true}}
    v.resize(80,4)
    if err:=v.apply(a2x.TerminalSnapshot{RunID:"r",Full:true,Seq:53,Cols:80,Rows:4,FirstLine:1,NextLine:5,
        Lines:[]a2x.ViewportLine{{Index:0,Text:"top"},{Index:1},{Index:2},{Index:3,Text:"bottom"}}});err!=nil{t.Fatal(err)}
    return v
}
func TestAgentViewportDeltaAndSafety(t *testing.T){
    v:=sampleViewport(t)
    s:=v.screen;s.Full=false;s.Seq=58;s.BaseSeq=51;s.Lines=[]a2x.ViewportLine{{Index:0,Text:"wrong"}}
    if err:=v.apply(s);err!=nil||!v.refresh||v.grid[0]!="top"||v.screen.Seq!=53{t.Fatal("failed to resync")}
    s.Full=true;s.Lines=[]a2x.ViewportLine{{Index:0},{Index:1},{Index:2},{Index:3}}
    if err:=v.apply(s);err!=nil||v.refresh{t.Fatal(err)}
    s.Full=false;s.Seq=62;s.BaseSeq=58;s.CursorVisible=true;s.CursorY=3;s.CursorX=5
    s.Lines=[]a2x.ViewportLine{{Index:0,Text:"\x1b[31m新\x1b[0m\x1b]52;c;no\a\x1b[?1049l\x1b[2J\r\n\u009b\u009d"}}
    if err:=v.apply(s);err!=nil||v.screen.Seq!=62{t.Fatal(err)}
    var out bytes.Buffer
    if err:=v.draw(&out);err!=nil{t.Fatal(err)}
    if !strings.Contains(out.String(),"\x1b[31m新\x1b[0m")||!strings.Contains(out.String(),"\x1b[4;6H"){t.Fatal(out.String())}
    for _,bad:=range []string{"\x1b]","\x1b[?1049","\a","\r","\n","\u009b","\u009d"}{if strings.Contains(out.String(),bad){t.Fatalf("unsafe output %q",out.String())}}
    if strings.Count(out.String(),"\x1b[2J")!=1{t.Fatal("remote clear screen")}
    if got:=viewportText("中👨‍👩‍👧‍👦e\u0301x",5);got!="中👨‍👩‍👧‍👦e\u0301"{t.Fatal(got)}
    s.BaseSeq=62;s.Seq=63;s.Lines=append(s.Lines,s.Lines[0])
    if v.apply(s)==nil||v.screen.Seq!=62{t.Fatal("duplicate row applied")}
    s.RunID="other";s.Lines=nil
    if v.apply(s)==nil{t.Fatal("cross-run response")}
}
func TestAgentViewportScrollAndInput(t *testing.T){
    v:=sampleViewport(t)
    k:=agentControlKeys{viewport:v}
    feed:=func(s string,control bool)string{
        var b []byte
        for i:=0;i<len(s);i++{data,actions:=k.feed([]byte{s[i]},control);if len(actions)>0{t.Fatal(actions)};b=append(b,data...)}
        return string(b)
    }
    if feed("\x1b[<64;1;1M",false)!=""||v.scroll==nil{t.Fatal("observer cannot scroll")}
    h:=v.scroll
    v.acceptPage(viewportPage{anchor:h,rows:a2x.TerminalScrollback{RunID:"r",FirstLine:3,NextLine:6,Truncated:true,Lines:[]a2x.ViewportLine{{Index:3,Text:"three"},{Index:4,Text:"four"}}}})
    if !h.native||!h.truncated||h.before!=3{t.Fatal(h)}
    next:=1
    v.acceptPage(viewportPage{anchor:h,messages:historyResult{Messages:[]historyLine{{"user","你好"},{"agent","answer"}},Next:&next}})
    if h.next!=1||h.line(1,4,53)!="three"||h.line(2,4,53)!="four"||!strings.Contains(h.line(0,4,53),"── terminal"){t.Fatal(h)}
    v.acceptPage(viewportPage{anchor:h,messages:historyResult{Messages:[]historyLine{{"user","first"}}}})
    if !h.done||!strings.Contains(h.older[len(h.older)-1],"› first"){t.Fatal(h)}
    s:=v.screen;s.Full=false;s.Seq=60;s.BaseSeq=53;s.Lines=[]a2x.ViewportLine{{Index:0,Text:"now"}}
    if err:=v.apply(s);err!=nil||h.frozen[0]!="top"||!strings.Contains(h.line(3,4,60),"new output"){t.Fatal(err)}
    if feed("x\r\x1dt"+pasteStart+"\x1b[F\x1dq"+pasteEnd,true)!=""||v.scroll==nil{t.Fatal("browsing leaked input")}
    if feed("\x1bOF",false)!=""||v.scroll!=nil||v.grid[0]!="now"{t.Fatal("End")}
    if feed("view",false)!=""{t.Fatal("observer input")}
    text:="alpha\x1b[5~\x1dq\x1b[20x"
    if got:=feed(pasteStart+text+pasteEnd,true);got!=text||v.scroll!=nil{t.Fatalf("plain paste %q",got)}
    v.screen.BracketedPaste=true;v.screen.ApplicationCursor=true
    if feed(pasteStart+text+pasteEnd,true)!=pasteStart+text+pasteEnd||feed("\x1b[A",true)!="\x1bOA"{t.Fatal("terminal input modes")}
    wheel:="\x1b[<65;2;1M"
    v.mouse="local";if feed(wheel,true)!=""{t.Fatal("local mouse forwarded")}
    v.mouse="agent";if feed(wheel,true)!=wheel{t.Fatal("agent mouse lost")}
    v.mouse="auto";if feed("\x1b[M"+string([]byte{96,33,33}),true)!=""||v.scroll==nil{t.Fatal("classic wheel")}
    v.acceptPage(viewportPage{anchor:h})
    if v.scroll.done{t.Fatal("stale page reused")}
}
func TestAgentViewportPageGuards(t *testing.T){
    v:=sampleViewport(t);v.move(100)
    h:=v.scroll
    v.acceptPage(viewportPage{anchor:h,rows:a2x.TerminalScrollback{RunID:"r",FirstLine:1,NextLine:5,HasMore:true,Lines:[]a2x.ViewportLine{{Index:3,Text:"gap"}}}})
    if !h.done||len(h.older)!=0{t.Fatal("noncontiguous history accepted")}
    h=&viewportHistory{next:1};next:=1
    h.messages(historyResult{Messages:[]historyLine{{"user","repeat"}},Next:&next},20)
    if !h.done||len(h.older)!=0{t.Fatal("message loop")}
    h=&viewportHistory{bytes:viewportHistoryBytes}
    if h.add("x")||!h.done{t.Fatal("history byte limit")}
    h=&viewportHistory{older:make([]string,viewportHistoryLines)}
    if h.add("")||!h.done{t.Fatal("history row limit")}
}

// The committed transcript was produced by the Agenux VT integration test.
// Re-run against a fresh fixture without requiring a live account or PTY.
func TestAgentViewportAgenuxContract(t *testing.T){
    path:=os.Getenv("JANUS_VIEWPORT_FIXTURE")
    if path==""{path="testdata/agenux-viewport-v1.json"}
    raw,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
    var fixture struct{
        Open a2x.TerminalAttachment
        Changed struct{AttachmentID,RunID string;Seq uint64}
        Snapshot,Delta a2x.TerminalSnapshot
        Scrollback a2x.TerminalScrollback
    }
    if err:=json.Unmarshal(raw,&fixture);err!=nil{t.Fatal(err)}
    a,h:=fixture.Open,fixture.Changed
    if a.ViewportVersion!=1||a.AttachmentID!=h.AttachmentID||a.RunID!=h.RunID||h.RunID!=fixture.Snapshot.RunID||h.Seq!=fixture.Delta.Seq{t.Fatal("binding mismatch")}
    v:=&agentViewport{};v.resize(a.Cols,a.Rows)
    if err:=v.apply(fixture.Snapshot);err!=nil{t.Fatal(err)}
    if err:=v.apply(fixture.Delta);err!=nil{t.Fatal(err)}
    var buf bytes.Buffer
    if err:=v.draw(&buf);err!=nil{t.Fatal(err)}
    for _,text:=range []string{"你好🌍","\x1b[32mgreen\x1b[m","updated"}{if !strings.Contains(buf.String(),text){t.Fatalf("missing %q",text)}}
    v.move(2);v.acceptPage(viewportPage{anchor:v.scroll,rows:fixture.Scrollback})
    if v.scroll.line(0,3,h.Seq)!="first"||v.scroll.line(1,3,h.Seq)!="second"{t.Fatal("history mismatch")}
}

func TestAgentViewportResizeKeepsInputBlocked(t *testing.T){
    v:=sampleViewport(t);v.move(3)
    s:=v.screen;s.Seq++;s.Rows=2;s.Lines=[]a2x.ViewportLine{{Index:0},{Index:1}}
    if err:=v.apply(s);err!=nil{t.Fatal(err)}
    k:=agentControlKeys{viewport:v}
    if sent,_:=k.feed([]byte("unsafe"),true);len(sent)!=0||v.scroll==nil{t.Fatal("resize forwarded browsing input")}
    if sent,_:=k.feed([]byte("\x1b[Fok"),true);string(sent)!="ok"{t.Fatal("End did not resume")}
    var out bytes.Buffer
    if err:=v.leave(&out,map[int]bool{25:false});err!=nil||!strings.Contains(out.String(),"\x1b[?25l"){t.Fatal("hidden cursor baseline")}
}

func TestAgentViewportDeepScrollback(t *testing.T){
    v:=sampleViewport(t)
    const rows=10000
    v.screen.NextLine=rows+1
    v.move(rows);h:=v.scroll
    for end:=rows+1;end>1;end-=100{
        if h.before!=int64(end){t.Fatal("cursor drift")}
        r:=a2x.TerminalScrollback{RunID:"r",FirstLine:1,NextLine:rows+1,HasMore:end>101}
        for i:=end-100;i<end;i++{
            r.Lines=append(r.Lines,a2x.ViewportLine{Index:int64(i),Text:strings.Repeat("x",64)+strconv.Itoa(i)})
        }
        v.acceptPage(viewportPage{anchor:h,rows:r})
    }
    if h.bytes<=512<<10||!strings.HasSuffix(h.line(0,4,h.seq),"x1")||h.before!=1||!h.native{t.Fatal("older terminal history lost")}
    v.move(-rows)
    if v.scroll!=nil{t.Fatal("did not return to live")}
}

func TestAgentViewportMessageBoundary(t *testing.T){
    t.Setenv("NO_COLOR","1")
    v:=sampleViewport(t)
    v.move(3)
    h:=v.scroll
    h.native=true
    next:=1
    v.acceptPage(viewportPage{anchor:h,messages:historyResult{Messages:[]historyLine{{"assistant","## Heading\n- **works**"}} ,Next:&next}})
    if h.line(0,4,53)!="Heading"||h.line(1,4,53)!="• works"||h.line(2,4,53)!="  ── terminal"{t.Fatal(h.older)}
    v.acceptPage(viewportPage{anchor:h,messages:historyResult{Messages:[]historyLine{{"user","保持 **原文**"}}}})
    if len(h.older)!=4||h.older[3]!="› 保持 **原文**"{t.Fatal(h.older)}
    if s:=h.line(3,4,53);s!="↑ 3  ·  End ↓"{t.Fatal(s)}
    v.move(1)
    if s:=h.line(3,4,54);!strings.Contains(s,"new output")||!strings.Contains(s,"start of messages"){t.Fatal(s)}
}

func TestAgentViewportFollowLive(t *testing.T){
    for _,key:=range []string{"\x1b[<65;1;1M","\x1b[6~","\x1b[F"}{
        v:=sampleViewport(t)
        v.move(300)
        h:=v.scroll
        h.add("only one row loaded")
        next:=v.screen;next.Seq++;next.Full=false;next.BaseSeq=h.seq;next.Lines=[]a2x.ViewportLine{{Index:0,Text:"live again"}}
        if err:=v.apply(next);err!=nil{t.Fatal(err)}
        if h.line(1,4,next.Seq)!="top"{t.Fatal("lost frozen grid")}
        k:=agentControlKeys{viewport:v}
        sent,_:=k.feed([]byte("blocked"+key+"ok"),true)
        if v.scroll!=nil||string(sent)!="ok"{t.Fatal("live input not restored",key,string(sent))}
        v.acceptPage(viewportPage{anchor:h})
        var out bytes.Buffer
        if err:=v.draw(&out);err!=nil||!strings.Contains(out.String(),"live again")||strings.Contains(out.String(),"End ↓"){t.Fatal(err,out.String())}
    }
}
