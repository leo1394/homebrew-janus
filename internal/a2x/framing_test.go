package a2x

import (
    "bufio"
    "strings"
    "testing"
)

func TestA2XFramingRejectsTruncatedTailWithoutPayload(t *testing.T){
    for _,tail:=range []string{`{"secret":"do-not-log`, `{"jsonrpc":"2.0"}`} {
        scanner:=bufio.NewScanner(strings.NewReader("{\"jsonrpc\":\"2.0\"}\n"+tail));scanner.Split(a2xLines)
        if !scanner.Scan(){t.Fatal("complete frame lost")}
        if scanner.Scan()||scanner.Err()==nil{t.Fatal("unterminated tail accepted")}
        if !strings.Contains(scanner.Err().Error(),"truncated A2X")||strings.Contains(scanner.Err().Error(),"do-not-log"){t.Fatal("unsafe or ambiguous error")}
    }
}
func TestA2XFramingKeepsBoundAndCRLF(t *testing.T){
    scanner:=bufio.NewScanner(strings.NewReader("{}\r\n{}\n"));scanner.Split(a2xLines)
    for i:=0;i<2;i++{if !scanner.Scan()||scanner.Text()!="{}"{t.Fatal("valid frame lost")}}
    if scanner.Scan()||scanner.Err()!=nil{t.Fatal("clean EOF failed")}
    scanner=bufio.NewScanner(strings.NewReader(strings.Repeat("x",4<<20)+"\n"));scanner.Buffer(make([]byte,4096),4<<20);scanner.Split(a2xLines)
    if scanner.Scan()||scanner.Err()==nil{t.Fatal("frame limit lost")}
}
