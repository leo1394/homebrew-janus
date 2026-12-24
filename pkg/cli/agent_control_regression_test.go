package cli

import (
    "bytes"
    "testing"
)
func TestControlPasteAndMouse(t *testing.T){
    paste:=pasteStart+"中文🙂\n\x1dq\x1dt\x1dr\x1dm\x1b[93;5u\x1b[109u\x1b]title\x1b"+pasteEnd
    for _,legacy:=range []bool{false,true}{
        for step:=1;step<=len(paste);step++{
            k:=agentControlKeys{legacy:legacy}
            var result []byte
            for i:=0;i<len(paste);i+=step{
                data,actions:=k.feed([]byte(paste[i:min(i+step,len(paste))]),true)
                if len(actions)!=0{t.Fatal("pasted command",actions)}
                result=append(result,data...)
            }
            if string(result)!=paste||k.paste{t.Fatal("paste changed",step)}
            for _,keys:=range []string{"\x1dm","\x1b[93;5u\x1b[109u"}{
                data,actions:=k.feed([]byte(keys+"\x03"),true)
                if string(data)!="\x03"||len(actions)!=1||actions[0]!="mouse"{t.Fatal("mouse or interrupt lost",data,actions)}
            }
        }
    }
    k:=agentControlKeys{legacy:true}
    data,actions:=k.feed([]byte("\x1dt\x1dr\x1dq"),true)
    if string(data)!="\x1dt\x1dr\x1dq"||len(actions)!=0{t.Fatal("legacy controls changed")}
}
func TestControlViewerPasteNeverTakesOver(t *testing.T){
    for split:=1;split<len(pasteStart);split++{
        k:=agentControlKeys{}
        k.feed([]byte(pasteStart[:split]),false)
        k.changeEpoch()
        if data,a:=k.feed([]byte(pasteStart[split:]+"secret\x1dt"+pasteEnd+"ok"),true);string(data)!="ok"||len(a)!=0{t.Fatal("partial opener leaked",split)}
        k.feed([]byte(pasteStart[:split]),true)
        head:=k.flush(true)
        tail,a:=k.feed([]byte(pasteStart[split:]+"\x1dq"+pasteEnd),true)
        if string(head)+string(tail)!=pasteStart+"\x1dq"+pasteEnd||len(a)!=0{t.Fatal("slow paste",split)}
    }
    k:=agentControlKeys{}
    if data,a:=k.feed([]byte(pasteStart+"private\x1dt"),false);len(data)+len(a)!=0{t.Fatal("viewer input escaped")}
    k.changeEpoch()
    if data,a:=k.feed([]byte("tail\x1dq"+pasteEnd+"ok"),true);string(data)!="ok"||len(a)!=0{t.Fatal("paste survived control change")}
    if data,a:=k.feed([]byte("\x1dm"),false);len(data)!=0||len(a)!=1||a[0]!="mouse"{t.Fatal("viewer local selection unavailable")}
}
func TestControlPrefixSurvivesTerminalReports(t *testing.T){
    for _,middle:=range []string{"x","\x1b[I","\x1b[O","\x1b[1;1R","\x1bP1+r4d73=\x1b\\"}{
        k:=agentControlKeys{};k.feed([]byte{29},true)
        k.feed([]byte(middle),true)
        out,actions:=k.feed([]byte("q\r"),true)
        if len(out)!=0||len(actions)!=1||actions[0]!="detach"{t.Fatalf("report %q leaked input: %q %v",middle,out,actions)}
    }
}
func TestControlEncodedDetachSplit(t *testing.T){
    for _,input:=range []string{"\x1b[93;5uq","\x1b[27;5;93~q","\x1b[93;5u\x1b[113u"}{
        for split:=1;split<=len(input);split++{
            k:=agentControlKeys{};var output []byte;var actions []string
            for i:=0;i<len(input);i+=split{end:=i+split;if end>len(input){end=len(input)};o,a:=k.feed([]byte(input[i:end]),true);output=append(output,o...);actions=append(actions,a...)}
            if len(output)!=0||len(actions)!=1||actions[0]!="detach"{t.Fatalf("encoded input split %d: %q %v",split,output,actions)}
        }
    }
}
func TestControlNoticeDoesNotWriteScreenText(t *testing.T){
    var out bytes.Buffer
    writeAgentControlNotice(&out,"control")
    if bytes.ContainsAny(out.Bytes(),"\r\n")||!bytes.HasPrefix(out.Bytes(),[]byte("\x1b]2;"))||!bytes.HasSuffix(out.Bytes(),[]byte{7}){t.Fatal("notice alters terminal screen")}
}

func TestControlOrdinaryKeysAndEscape(t *testing.T){
    for _,input:=range []string{"hello\r","\x1b[A","\x1b[1;5C","\x1b[200~text\x1b[201~"}{
        k:=agentControlKeys{};var got []byte
        for _,b:=range []byte(input){out,actions:=k.feed([]byte{b},true);if len(actions)!=0{t.Fatal(actions)};got=append(got,out...)}
        if string(got)!=input{t.Fatalf("ordinary input changed: %q",got)}
    }
    k:=agentControlKeys{};k.feed([]byte{27},true);if string(k.flush(true))!="\x1b"{t.Fatal("standalone escape lost")}
    k.feed([]byte{29,27},true);if len(k.flush(true))!=0{t.Fatal("local escape leaked")}
    out,actions:=k.feed([]byte("q"),true);if len(out)!=0||len(actions)!=1||actions[0]!="detach"{t.Fatal("prefix lost after report timeout")}
}
