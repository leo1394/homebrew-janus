package cli

import (
    "bytes"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

func TestGeometryReplayKeepsEmptyFramesAndHistoricalDimensions(t *testing.T){
    var sizes [][2]int;var out bytes.Buffer
    o:=agentOutput{geometry:func(c,r int){sizes=append(sizes,[2]int{c,r})}}
    o.start(a2x.TerminalAttachment{RunID:"run",FirstSeq:1,Cols:120,Rows:40})
    replay:=a2x.TerminalReplay{RunID:"run",Frames:[]a2x.TerminalFrame{{Seq:1,Data:"YQ==",Cols:80,Rows:24},{Seq:2,Data:"",Cols:120,Rows:40},{Seq:3,Data:"Yg==",Cols:120,Rows:40}}}
    if err:=o.replay(replay,&out);err!=nil{t.Fatal(err)}
    if o.last!=3||out.String()!="ab"||len(sizes)!=3||sizes[0]!=[2]int{80,24}||sizes[1]!=[2]int{120,40}{t.Fatal(o.last,out.String(),sizes)}
    if err:=o.replay(replay,&out);err!=nil{t.Fatal(err)}
    if len(sizes)!=3||out.String()!="ab"{t.Fatal("duplicate frame reapplied")}
}
