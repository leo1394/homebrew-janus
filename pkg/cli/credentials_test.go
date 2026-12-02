package cli

import (
    "bytes"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestWebsiteDomainFlagsRejectAmbiguityBeforeNativeUI(t *testing.T){
    for _,args:=range [][]string{
        {"credential","--add","website","--domain","example.com","--url","https://example.com/login","--username","alice"},
        {"credential","--add","website","--domain","example.com/login","--username","alice"},
    }{
        cmd,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"base")},Runtime:&credentialRuntime{}});if err!=nil{t.Fatal(err)}
        cmd.SetOut(&bytes.Buffer{});cmd.SetErr(&bytes.Buffer{});cmd.SetArgs(args)
        if err:=cmd.Execute();err==nil||!(strings.Contains(err.Error(),"either --domain")||strings.Contains(err.Error(),"exact hostname")){t.Fatalf("expected input validation: %v",err)}
    }
}
