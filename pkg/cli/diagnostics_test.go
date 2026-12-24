package cli

import (
    "bytes"
    "context"
    "errors"
    "fmt"
    "io"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/spf13/cobra"
)

func TestActionableFailureCategories(t *testing.T){
    cases:=[]struct{path,message,stage,action string}{
        {"janus spawn","terminal entry cancelled [TERMINAL_INPUT]","Credential input","--input tty"},
        {"janus spawn","mismatch [PASSWORD_MISMATCH]","Credential input","same device or account password"},
        {"janus spawn","expired [INPUT_TIMEOUT]","Credential input","180 seconds"},
        {"janus spawn","cancelled [INPUT_CANCELLED]","Credential input","Retry when ready"},
        {"janus spawn","invalid [INVALID_INPUT]","Credential input","control characters"},
        {"janus spawn","missing [INPUT_UNAVAILABLE]","Credential input","--input tty"},
        {"janus rotate","locked [KEYCHAIN_LOCKED]","Credential storage","Unlock the login Keychain"},
        {"janus spawn","cancelled [KEYCHAIN_UNLOCK_CANCELLED]","Credential storage","Retry when ready"},
        {"janus spawn","timeout [KEYCHAIN_UNLOCK_TIMEOUT]","Credential storage","60 seconds"},
        {"janus rotate","failed [KEYCHAIN_UNLOCK_FAILED]","Credential storage","macOS status"},
        {"janus spawn","interaction [KEYCHAIN_INTERACTION_REQUIRED]","Credential storage","Unlock the login Keychain"},
        {"janus spawn","denied [KEYCHAIN_AUTH_DENIED]","Credential storage","login Keychain password"},
        {"janus connect","unknown device x","Saved device lookup","janus devices"},
        {"janus remove","native authorization was not completed [APPROVAL_NOT_COMPLETED]","Native credential operation","does not distinguish"},
        {"janus credential","native helper rejected caller [CALLER_VALIDATION_FAILED]","Native credential operation","signature verification enabled"},
        {"janus spawn agent","instance discovery failed: exit status 255","Agenux discovery over SSH","--instance"},
        {"janus connect","named device identity changed; owner review required","Saved identity or external binding","Do not automatically overwrite"},
        {"janus connect","A2X error -32000: Terminal already attached","Session control ownership","explicit takeover"},
        {"janus connect","SSH master creation failed: exit status 255","SSH transport","not determined by an exit status"},
        {"janus browser install","invalid browser registration","Browser registration","janus browser list"},
        {"janus browser export","extension directory must be new: file exists","Output directory creation","Choose a new directory"},
        {"janus profile","no cached profile; connect to the device or run janus profile ID --refresh","Cached profile lookup","--refresh"},
        {"janus devices","MOBILE_PLUGIN_DOWNLOAD: asset at github.com: connection reset","GitHub release download","janus plugin install mobile-devices"},
        {"janus plugin upgrade","MOBILE_PLUGIN_DOWNLOAD: release metadata at api.github.com: timeout","GitHub release download","janus plugin upgrade mobile-devices"},
        {"janus upgrade","offline verification failed: invalid release signature","Signed release verification","janus upgrade --diagnose"},
        {"janus upgrade","administrator authorization or offline installation failed: exit status 1","Ubuntu installation","janus plugin list"},
        {"janus upgrade","release signature download: TCP connection timed out","GitHub release download","janus upgrade --diagnose"},
        {"janus upgrade","prepare remote-approval: approval service busy","Plugin preparation","active approval sessions"},
        {"janus upgrade","Homebrew did not finish, but Janus Core v1.2.0 was verified at /fixture/bin/janus: timed out","Homebrew upgrade","janus plugin list"},
        {"janus upgrade","Janus Core is at v1.2.0; plugin upgrade incomplete: remote-approval","Plugin activation","same upgrade command"},
        {"janus upgrade","ambiguous installation ownership; reinstall explicitly","Installation ownership or version","original package manager"},
        {"janus upgrade","prepare Homebrew bottle: missing Homebrew release bottle","Homebrew bottle verification","checksum"},
        {"janus upgrade","prepare upgrade: release archive download: connection closed early","GitHub release download","janus upgrade"},
        {"janus agent session import","HISTORY_SOURCE_DELETED","Import tombstone check","Do not remove the tombstone"},
        {"janus spawn mysql","database connection failed","Database connection setup","do not disable TLS"},
    }
    for _,c:=range cases{t.Run(c.message,func(t *testing.T){d:=diagnoseFailure(c.path,errors.New(c.message));if d.stage!=c.stage||!strings.Contains(strings.Join(d.actions," "),c.action){t.Fatal(d)};var out bytes.Buffer;renderFailure(&out,d);s:=out.String();if strings.Index(s,"Failed at:")>strings.Index(s,"Next steps:")||strings.Contains(s,"\x1b")||strings.Contains(s,"Run 'janus help' for usage"){t.Fatal(s)}})}
}
func TestUnknownFailureDoesNotInventCause(t *testing.T){
    var out bytes.Buffer;renderFailure(&out,diagnoseFailure("janus connect",errors.New("opaque remote failure")))
    s:=out.String();if !strings.Contains(s,"not determined")||!strings.Contains(s,"opaque remote failure")||strings.Contains(s,"Authentication failed")||strings.Contains(s,"janus help"){t.Fatal(s)}
    d:=diagnoseFailure("janus connect",fmt.Errorf("read stream: %w",io.EOF));if d.stage!="Connection I/O"{t.Fatal(d)}
    d=diagnoseFailure("janus connect",context.DeadlineExceeded);if d.stage!="Operation deadline"{t.Fatal(d)}
}
func TestFailureReportingHasOneHelpAndKeepsSuggestions(t *testing.T){
    d:=diagnoseFailure("janus devices",errors.New("unknown flag: --jsno\nDid you mean '--json'?\nRun 'janus help devices' for options."))
    var out bytes.Buffer;renderFailure(&out,d);s:=out.String()
    if strings.Count(s,"--help")!=1||!strings.Contains(s,"Did you mean '--json'")||strings.Contains(s,"Run 'janus help"){t.Fatal(s)}
}
func TestReportErrorPreservesProtocolAndReportedErrors(t *testing.T){
    root:=&cobra.Command{Use:"janus"};bridge:=&cobra.Command{Use:"bridge"};root.AddCommand(bridge)
    var out,stderr bytes.Buffer;root.SetOut(&out);root.SetErr(&stderr)
    ReportError(bridge,errors.New("protocol failed"));if out.Len()!=0||strings.Contains(stderr.String(),"Next steps:")||strings.Contains(stderr.String(),"\x1b"){t.Fatal(out.String(),stderr.String())}
    stderr.Reset();ReportError(root,&reportedBatchError{"already printed"});if stderr.Len()!=0{t.Fatal("duplicate report",stderr.String())}
    ReportError(root,commandError("janus spawn mysql",errors.New("expected USER@HOST")));if !strings.Contains(stderr.String(),"janus spawn mysql --help"){t.Fatal(stderr.String())}
}
func TestNestedUnknownCommandActionUsesFullPath(t *testing.T){
    root,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"store")}});if err!=nil{t.Fatal(err)}
    var out bytes.Buffer;root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"agent","a2a"})
    cmd,err:=root.ExecuteC();if err==nil{t.Fatal("unknown command accepted")};ReportError(cmd,err)
    s:=out.String();if !strings.Contains(s,"a2x")||!strings.Contains(s,"janus agent --help")||strings.Contains(s,"Next steps:"){t.Fatal(s)}
}
func TestDiagnosticTextCannotInjectTerminalControls(t *testing.T){
    var out bytes.Buffer;renderFailure(&out,diagnoseFailure("janus connect",errors.New("remote\x1b[31m\r\x00failure\u202e")))
    if strings.Contains(out.String(),"[31m")||strings.ContainsAny(out.String(),"\x1b\r\x00\u202e"){t.Fatal("terminal controls passed through")}
}

func TestExplicitCancellationIsOneLine(t *testing.T){
    for _,message:=range []string{"device selection cancelled","credential selection cancelled","account selection canceled","terminal selection cancelled","session selection cancelled","instance selection cancelled","session operation canceled","context canceled"}{
        var out bytes.Buffer;renderFailure(&out,diagnoseFailure("janus rotate",errors.New(message)))
        if out.String()!="Failed: "+message+"\n"{t.Fatal(out.String())}
    }
}
func TestAmbiguousCancellationKeepsDiagnostic(t *testing.T){
    for _,message:=range []string{"MFA entry cancelled or unavailable","native authorization was not completed [APPROVAL_NOT_COMPLETED]","native credential operation timed out [APPROVAL_TIMEOUT]","write outcome unknown: context canceled"}{
        var out bytes.Buffer;renderFailure(&out,diagnoseFailure("janus rotate",errors.New(message)))
        if !strings.Contains(out.String(),"Next steps:"){t.Fatal("ambiguous failure collapsed",out.String())}
    }
}
func TestProtocolSelectionCancellationHasNoGenericFooter(t *testing.T){
    root:=&cobra.Command{Use:"janus"};bridge:=&cobra.Command{Use:"bridge"};root.AddCommand(bridge)
    var out bytes.Buffer;root.SetErr(&out);ReportError(bridge,errors.New("device selection cancelled"))
    if out.String()!="Failed: device selection cancelled\n"{t.Fatal(out.String())}
}
func TestSpawnMySQLArgumentErrorHasSpecificHelp(t *testing.T){
    root,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"store")}});if err!=nil{t.Fatal(err)}
    var out bytes.Buffer;root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"spawn","mysql","--not-an-option"})
    cmd,err:=root.ExecuteC();if err==nil{t.Fatal("bad option accepted")};ReportError(cmd,err)
    if !strings.Contains(out.String(),"janus spawn mysql --help")||strings.Count(out.String(),"Next steps:")!=1{t.Fatal(out.String())}
}

func TestMachineCommandGroupStillExplainsUnknownSubcommand(t *testing.T){
    root,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"store")}});if err!=nil{t.Fatal(err)}
    var out bytes.Buffer;root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"agent","grant","creat"})
    cmd,err:=root.ExecuteC();if err==nil{t.Fatal("unknown nested command accepted")};ReportError(cmd,err)
    if !strings.Contains(out.String(),"janus agent grant --help")||!strings.Contains(out.String(),"The most similar commands are:")||strings.Contains(out.String(),"Next steps:"){t.Fatal(out.String())}
}
