package cli

import (
    "strings"
    "testing"
)

func TestApprovalModes(t *testing.T){
    for _,mode:=range []string{"local","remote","either","both"}{
        if !validApproval(mode,0)||validApproval(mode,2){t.Fatal("threshold on single owner policy",mode)}
    }
    for _,mode:=range []string{"","all","LOCAL","local ","quorum"}{
        if validApproval(mode,0){t.Fatal("ambiguous mode",mode)}
    }
    for _,n:=range []int{-1,1,17}{
        if validApproval("quorum",n){t.Fatal("invalid threshold",n)}
    }
    if !validApproval("quorum",2)||!validApproval("quorum",16){t.Fatal("valid threshold")}
    q:=approvalSettings{"quorum",2,[]string{"a","b","c"}}
    if approvalLabel(q)!="quorum 2/3"{t.Fatal("threshold display")}
    if strings.Contains(approvalLabel(approvalSettings{}),"local"){t.Fatal("unknown treated as local")}
}

func TestApprovalAddressRequiredOnlyForPhonePolicyChanges(t *testing.T){
    for _,mode:=range []string{"remote","either","both","quorum"}{
        if !needsApprovalAddress(map[string]any{"op":"set","mode":mode}){t.Fatal(mode)}
    }
    if !needsApprovalAddress(map[string]any{"op":"phones","mode":"quorum"}){t.Fatal("interactive quorum")}
    for _,q:=range []map[string]any{{"op":"set","mode":"local"},{"op":"show"},{"op":"phones"},{"op":"pair"}}{
        if needsApprovalAddress(q){t.Fatal("unexpected transport dependency",q)}
    }
}

func TestApprovalAddressGuidance(t *testing.T){
    for _,err:=range []error{errApprovalAddress,errApprovalService}{
        d:=diagnoseFailure("janus approval set",err)
        steps:=strings.Join(d.actions,"\n")
        for _,want:=range []string{"janus approval transport show","sudo janus approval transport set private --private-endpoint","sudo janus approval transport set relay --relay-origin"}{
            if d.stage==""||!strings.Contains(steps,want){t.Fatal("missing notification address guidance",want)}
        }
    }
}
