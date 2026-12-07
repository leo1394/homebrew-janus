package cli

import (
    "bytes"
    "testing"
)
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
