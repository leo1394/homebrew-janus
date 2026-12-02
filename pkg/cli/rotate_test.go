package cli

import (
    "bytes"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestRotateUsesCredentialRecoveryByIDAndName(t *testing.T){
    for _,byName:=range []bool{false,true}{
        s:=store.Store{Root:filepath.Join(t.TempDir(),"base")};p,_,err:=s.Add("fixture","example.com",22);if err!=nil{t.Fatal(err)}
        if err=s.Rename(p.ID,"Test Device");err!=nil{t.Fatal(err)}
        target:=p.ID;if byName{target="Test Device"}
        runtime:=&credentialRuntime{};cmd,err:=New(Options{Store:s,Runtime:runtime});if err!=nil{t.Fatal(err)}
        var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs([]string{"rotate",target})
        if err=cmd.Execute();err!=nil||runtime.recovered!=p.ID{t.Fatal("rotate did not reuse recovery",err)}
        if !strings.Contains(out.String(),"Previous Keychain item and active sessions are preserved"){t.Fatal(out.String())}
    }
}
func TestRotateSelectionAndArguments(t *testing.T){
    for _,args:=range [][]string{{"rotate"},{"rotate","one","two"},{"rotate","--remove","one"}}{
        cmd,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"base")},Runtime:&credentialRuntime{}});if err!=nil{t.Fatal(err)}
        cmd.SetOut(&bytes.Buffer{});cmd.SetErr(&bytes.Buffer{});cmd.SetArgs(args);err=cmd.Execute()
        if err==nil{t.Fatal("invalid rotate accepted",args)}
        if len(args)==1&&!strings.Contains(err.Error(),"no eligible accounts or devices"){t.Fatal("no-target rotate did not reach shared selector",err)}
    }
}
func TestRotateHelpAndCompletion(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")};p,_,err:=s.Add("fixture","example.com",22);if err!=nil{t.Fatal(err)};if err=s.Rename(p.ID,"Rotate Target");err!=nil{t.Fatal(err)}
    out,err:=execute(t,s,"rotate","--help");if err!=nil||!strings.Contains(out,"Equivalent to janus credential --rotate")||strings.Contains(out,"--remove"){t.Fatal(out,err)}
    out,err=execute(t,s,"__complete","rotate","Ro");if err!=nil||!strings.Contains(out,"Rotate Target"){t.Fatal(out,err)}
    out,err=execute(t,s,"credential","--help");if err!=nil||!strings.Contains(out,"Rotate credentials by account or device ID/name; preserve the previous entry"){t.Fatal(out,err)}
}
