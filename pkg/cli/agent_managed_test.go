package cli

import (
    "bytes"
    "encoding/base64"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/selector"
)
func TestManagedViewerKeysRequireExplicitTakeover(t *testing.T){
    k:=agentControlKeys{}
    output,actions:=k.feed([]byte("dangerous\r"),false);if len(output)!=0||len(actions)!=0{t.Fatal("viewer input escaped")}
    _,actions=k.feed([]byte{29,'t'},false);if len(actions)!=1||actions[0]!="takeover"{t.Fatal(actions)}
    output,actions=k.feed([]byte("y"),true);if string(output)!="y"||len(actions)!=0{t.Fatal("follow-up y consumed")}
    output,_=k.feed([]byte("normal"),true);if string(output)!="normal"{t.Fatal("controller input lost")}
    output,_=k.feed([]byte{29,29},true);if len(output)!=1||output[0]!=29{t.Fatal("escaped prefix lost")}
}
func TestManagedOccupiedSessionsRemainViewable(t *testing.T){
    got,err:=chooseAgentSession([]a2x.Session{{ID:"busy",TerminalAttached:func()*bool{v:=true;return &v}()}},"busy",func(rows []selector.Candidate)(selector.Candidate,bool,error){for _,r:=range rows{if r.Path=="busy"{if r.Disabled||r.Detail==""{t.Fatal(r)};return r,true,nil}};t.Fatal("missing session");return selector.Candidate{},false,nil},true)
    if err!=nil||got!="busy"{t.Fatal(got,err)}
}
func TestManagedOutputDeduplicatesAndReportsGaps(t *testing.T){
    gaps:=0;o:=agentOutput{gap:func(){gaps++}};o.start(a2x.TerminalAttachment{FirstSeq:3,OutputGap:true})
    var out bytes.Buffer
    r:=a2x.TerminalReplay{Frames:[]a2x.TerminalFrame{{Seq:3,Data:base64.StdEncoding.EncodeToString([]byte("a"))},{Seq:4,Data:base64.StdEncoding.EncodeToString([]byte("b"))}}}
    if err:=o.replay(r,&out);err!=nil{t.Fatal(err)};if err:=o.replay(r,&out);err!=nil{t.Fatal(err)}
    if out.String()!="ab"||gaps!=1{t.Fatal(out.String(),gaps)}
    o.frame(6,[]byte("c"),&out);if gaps!=2{t.Fatal("gap hidden")}
}

func TestImportCandidatesDoNotTreatBusyHistoryAsAttachable(t *testing.T){
    rows,err:=importRows([]importCandidate{{CandidateID:"one",Type:"pi",State:"snapshot",Importable:true},{CandidateID:"two",Type:"opencode",State:"unavailable",Importable:true,Reason:"EXTERNAL_SESSION_BUSY"}})
    if err!=nil||len(rows)!=2||rows[0].Disabled||!rows[1].Disabled||rows[1].DisabledReason==""{t.Fatal(rows,err)}
    if _,err:=importRows([]importCandidate{{CandidateID:"same"},{CandidateID:"same"}});err==nil{t.Fatal("duplicate source accepted")}
}
