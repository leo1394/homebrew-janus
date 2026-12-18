package cli

import (
    "bytes"
    "context"
    "errors"
    "path/filepath"
    "strings"
    "testing"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type batchRuntime struct{
    janus.SSHRuntime
    calls []string
    failID string
}
func(r *batchRuntime)Disconnect(_ context.Context,p janus.Profile)error{
    r.calls=append(r.calls,p.ID);if p.ID==r.failID{return errors.New("fixture failure")};return nil
}
func(r *batchRuntime)DeleteCredential(ctx context.Context,p janus.Profile)error{return r.Disconnect(ctx,p)}

func TestBatchContinuesAndDeduplicates(t *testing.T){
    for _,command:=range []string{"disconnect","remove"}{t.Run(command,func(t *testing.T){
        s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
        first,_,err:=s.Add("alice","one.example",22);if err!=nil{t.Fatal(err)}
        bad,_,err:=s.Add("alice","two.example",22);if err!=nil{t.Fatal(err)}
        last,_,err:=s.Add("alice","three.example",22);if err!=nil{t.Fatal(err)}
        r:=&batchRuntime{failID:bad.ID}
        cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
        var output bytes.Buffer;cmd.SetOut(&output);cmd.SetErr(&output)
        cmd.SetArgs([]string{command,"missing",first.Name,displayID(first.ID),bad.Name,last.ID})
        if err:=cmd.Execute();err==nil{t.Fatal("partial failure must return nonzero")}
        if strings.Join(r.calls,",")!=strings.Join([]string{first.ID,bad.ID,last.ID},","){t.Fatal("batch stopped or repeated an operation",r.calls)}
        if !strings.Contains(output.String(),"Total: 5  Succeeded: 2  Failed: 1  Unmatched: 1  Duplicates skipped: 1"){t.Fatal(output.String())}
        rows,err:=s.List();if err!=nil{t.Fatal(err)}
        if command=="remove"{if len(rows)!=1||rows[0].ID!=bad.ID{t.Fatal("failed credential deletion must preserve device",rows)}}else if len(rows)!=3{t.Fatal("disconnect removed records",rows)}
    })}
}
func TestBatchSuccessAndRepeatedArgumentCompletion(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    first,_,err:=s.Add("alice","one.example",22);if err!=nil{t.Fatal(err)}
    second,_,err:=s.Add("alice","two.example",22);if err!=nil{t.Fatal(err)}
    r:=&batchRuntime{}
    cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
    var output bytes.Buffer;cmd.SetOut(&output);cmd.SetErr(&output);cmd.SetArgs([]string{"disconnect",first.ID,second.ID})
    if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    if len(r.calls)!=2||!strings.Contains(output.String(),"Succeeded: 2  Failed: 0"){t.Fatal(output.String(),r.calls)}
    for _,command:=range []string{"disconnect","remove"}{out,err:=execute(t,s,"__complete",command,first.Name,"alice@two");if err!=nil||!strings.Contains(out,second.Name){t.Fatal(out,err)}}
}
func TestBatchNumbersHonorColor(t *testing.T){
    if batchNumber(2,"32",true)!="\x1b[1;32m2\x1b[0m"||batchNumber(2,"32",false)!="2"{t.Fatal("incorrect summary highlighting")}
}

func TestMixedRemovalTargetsAndAmbiguity(t *testing.T){
    account:=janus.Profile{ID:"acc00123456789abcdef0123456789ab",Name:"shared",Platform:"credential",Type:"mysql"}
    device:=janus.Profile{ID:"terminal:00000000-0000-4000-8000-000000000001",Name:"shared"}
    rows:=[]janus.Profile{device,account}
    if _,err:=resolveBatchTarget(rows,"shared");err==nil{t.Fatal("ambiguous name accepted")}
    got,err:=resolveBatchTarget(rows,account.ID);if err!=nil||got.ID!=account.ID{t.Fatal(err)}
    cmd,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"base")},Runtime:&batchRuntime{}});if err!=nil{t.Fatal(err)}
    var output bytes.Buffer;cmd.SetOut(&output);cmd.SetErr(&output)
    calls:=[]string{}
    err=runTargetBatch(cmd,rows,[]string{"missing",device.ID,account.ID,account.ID},func(p janus.Profile)error{calls=append(calls,p.ID);return nil})
    if err==nil||len(calls)!=2||!strings.Contains(output.String(),"Succeeded: 2  Failed: 0  Unmatched: 1  Duplicates skipped: 1"){t.Fatal(output.String(),err,calls)}
}

func TestRemoveDevicesBeforeAccountsAndKeepReferenceProtection(t *testing.T){
    for _,scenario:=range []string{"all-selected","reference-unselected","device-failed","credential-cancelled"}{t.Run(scenario,func(t *testing.T){
        s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
        first,a,_,err:=s.PrepareMySQL("fixture","db.example",3306,"first","");if err!=nil{t.Fatal(err)}
        first,err=s.RegisterMySQL(first,a);if err!=nil{t.Fatal(err)}
        // Older per-database entries with different TLS policies must stay separate.
        second:=first;second.ID="database:22222222-3333-4444-5555-666666666666";second.Name="second";second.Database="second";second.DatabaseTLS="disabled"
        if err=s.Save([]janus.Profile{first,second});err!=nil{t.Fatal(err)}
        account:=janus.Profile{ID:a.ID,Name:a.Name,Platform:"credential",Type:"mysql"}
        rows:=[]janus.Profile{first,second,account};args:=[]string{account.ID,first.ID,account.Name}
        if scenario!="reference-unselected"{args=append(args,second.ID)}
        var output bytes.Buffer;cmd:=&cobra.Command{Use:"remove"};cmd.SetOut(&output);cmd.SetErr(&output)
        calls:=[]string{};credentialCalls:=0
        err=runTargetBatch(cmd,rows,args,func(p janus.Profile)error{
            calls=append(calls,p.ID)
            if p.Platform=="credential"{return s.RemoveAccount(p.ID,func(store.Account)error{credentialCalls++;if scenario=="credential-cancelled"{return errors.New("native approval cancelled")};return nil})}
            if scenario=="device-failed"&&p.ID==second.ID{return errors.New("device removal failed")}
            return s.Remove(p.ID,func(janus.Profile)error{t.Fatal("MySQL device removal tried deleting shared credential");return nil})
        })
        if calls[len(calls)-1]!=account.ID{t.Fatal("account executed before devices",calls)}
        if scenario=="all-selected"{if err!=nil||credentialCalls!=1{t.Fatal("combined removal failed",err,output.String())};accounts,_:=s.Accounts();if len(accounts)!=0{t.Fatal("account retained")}}else{
            if err==nil||!strings.Contains(err.Error(),"devices or accounts"){t.Fatal("failure summary is misleading",err)}
            if _,err:=s.Account(a.ID);err!=nil{t.Fatal("failed account removal lost metadata")}
            if scenario!="credential-cancelled"{if credentialCalls!=0{t.Fatal("referenced credential removal attempted")};for _,text:=range []string{"selected MySQL account",second.Name,"same batch"}{if !strings.Contains(output.String(),text){t.Fatalf("missing %q: %s",text,output.String())}}}
        }
        if !strings.Contains(output.String(),"Duplicates skipped: 1"){t.Fatal("deduplication lost",output.String())}
    })}
}

func TestRemovalReferenceReportAndFinalSummary(t *testing.T){
    account:=janus.Profile{ID:"janusacc-1111-2222-3333-444444444444",Name:"fixture account",Platform:"credential",Type:"mysql"}
    devices:=[]janus.Profile{{ID:"database:00000000-0000-4000-8000-000000000001",Name:"First saved name"},{ID:"database:00000000-0000-4000-8000-000000000002",Name:"Second saved name"}}
    var output bytes.Buffer;cmd:=&cobra.Command{Use:"remove"};cmd.SetOut(&output);cmd.SetErr(&output)
    err:=runTargetBatch(cmd,[]janus.Profile{account},[]string{account.ID},func(janus.Profile)error{return &store.AccountReferencedError{Kind:"MySQL",Devices:devices}})
    if !ErrorAlreadyReported(err){t.Fatal("batch error would append generic error/help",err)}
    text:=output.String()
    for _,device:=range devices{if !strings.Contains(text,device.ID+" • "+device.Name){t.Fatal("missing reference row",text)}}
    if !strings.HasPrefix(text,"Removal failed:")||!strings.HasSuffix(text,"Total: 1  Succeeded: 0  Failed: 1\n"){t.Fatal("report order incorrect",text)}
    for _,unexpected:=range []string{"The account has been retained.","Unmatched:","Duplicates skipped:","Run 'janus help'","\x1b["}{if strings.Contains(text,unexpected){t.Fatal("unexpected report content",unexpected,text)}}
    if ErrorAlreadyReported(errors.New("ordinary error")){t.Fatal("ordinary error suppressed")}
}
