package cli

import (
    "bytes"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestBrowserExportAndPrivateRegistration(t *testing.T){
    home:=t.TempDir();t.Setenv("HOME",home);root:=filepath.Join(home,"registry");if err:=os.Mkdir(root,0700);err!=nil{t.Fatal(err)}
    s:=store.Store{Root:root};run:=func(args ...string)error{cmd:=browserCommand(s,strings.Repeat("a",64));cmd.SetArgs(args);cmd.SetOut(&bytes.Buffer{});cmd.SetErr(&bytes.Buffer{});return cmd.Execute()}
    extension:=filepath.Join(home,"extension");if err:=run("export",extension);err!=nil{t.Fatal(err)}
    if _,err:=os.Stat(filepath.Join(extension,"manifest.json"));err!=nil{t.Fatal(err)}
    if err:=run("export",extension);err==nil{t.Fatal("existing extension overwritten")}
    id:=strings.Repeat("a",32)
    if err:=run("install","--extension-id",id,"--idle-timeout","4m");err==nil{t.Fatal("short timeout accepted")}
    if err:=run("install","--extension-id",id,"--idle-timeout","5m");err!=nil{t.Fatal(err)}
    manifest:=filepath.Join(home,"Library","Application Support","Google","Chrome","NativeMessagingHosts","com.janus.ai.confidential.browser.json")
    data,err:=os.ReadFile(manifest);if err!=nil{t.Fatal(err)};if !bytes.Contains(data,[]byte("chrome-extension://"+id+"/")){t.Fatal("extension allowlist missing")}
    launcher,err:=os.ReadFile(filepath.Join(root,"browser","chrome-host"));if err!=nil{t.Fatal(err)}
    if !bytes.Contains(launcher,[]byte("JANUS_DEV_DATA_DIR="))||!bytes.Contains(launcher,[]byte("--idle-timeout '5m0s'")){t.Fatal("development isolation or timeout lost")}
    if err:=run("uninstall","chrome");err!=nil{t.Fatal(err)};if _,err:=os.Stat(manifest);!os.IsNotExist(err){t.Fatal("manifest not removed")}
    if _,err:=os.Stat(extension);err!=nil{t.Fatal("uninstall removed extension source")}
}

func TestBrowserListReadOnlyAndRegistrationStates(t *testing.T){
    home:=t.TempDir();t.Setenv("HOME",home);root:=filepath.Join(home,"absent-registry")
    s:=store.Store{Root:root}
    run:=func(args ...string)string{t.Helper();var out bytes.Buffer;cmd:=browserCommand(s,"");cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs(args);if err:=cmd.Execute();err!=nil{t.Fatal(err)};return out.String()}
    output:=run("list")
    if !strings.Contains(output,"Chrome")||!strings.Contains(output,"Edge")||strings.Count(output,"not registered")!=2{t.Fatal(output)}
    if _,err:=os.Stat(root);!os.IsNotExist(err){t.Fatal("list created registry")}
    if _,err:=os.Stat(filepath.Join(home,"Library"));!os.IsNotExist(err){t.Fatal("list created browser directory")}
    id:=strings.Repeat("b",32);run("install","--browser","edge","--extension-id",id)
    config:=filepath.Join(root,"browser","edge.json");before,err:=os.ReadFile(config);if err!=nil{t.Fatal(err)}
    output=run("list");if !strings.Contains(output,id)||!strings.Contains(output,"registered (files consistent)")||!strings.Contains(output,"enabled state"){t.Fatal(output)}
    after,_:=os.ReadFile(config);if !bytes.Equal(before,after){t.Fatal("list mutated config")}
    manifest:=filepath.Join(home,"Library","Application Support","Microsoft Edge","NativeMessagingHosts","com.janus.ai.confidential.browser.json")
    data,_:=os.ReadFile(manifest);bad:=bytes.ReplaceAll(data,[]byte(id),[]byte(strings.Repeat("c",32)));if err:=os.WriteFile(manifest,bad,0600);err!=nil{t.Fatal(err)}
    if output=run("list");!strings.Contains(output,"mismatched native manifest"){t.Fatal(output)}
    if err:=os.Remove(manifest);err!=nil{t.Fatal(err)}
    if output=run("list");!strings.Contains(output,"native manifest missing"){t.Fatal(output)}
    if _,err:=os.Stat(manifest);!os.IsNotExist(err){t.Fatal("list repaired manifest")}
    if err:=os.WriteFile(config,[]byte("invalid"),0600);err!=nil{t.Fatal(err)}
    if output=run("list");!strings.Contains(output,"invalid extension registration"){t.Fatal(output)}
}
