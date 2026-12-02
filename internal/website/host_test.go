package website

import (
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "errors"
    "path/filepath"
    "os"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func fixture(t *testing.T)(*Host,store.Account,Target,*time.Time){
    t.Helper();root,err:=os.MkdirTemp("/private/tmp","jw-");if err!=nil{t.Fatal(err)};t.Cleanup(func(){os.RemoveAll(root)});s:=store.Store{Root:root};a,err:=s.PrepareWebsiteAccount("https://example.com/login","alice@example.com","Example");if err!=nil{t.Fatal(err)}
    if err=s.RegisterWebsiteAccount(a);err!=nil{t.Fatal(err)};now:=time.Now()
    h:=&Host{Store:s,Browser:"Chrome",Now:func()time.Time{return now},Password:func(context.Context,store.Account,string,string,bool)([]byte,error){return []byte("synthetic-test-only"),nil},Confirm:func(context.Context,store.Account,string)error{return nil}}
    if err=h.Init();err!=nil{t.Fatal(err)};t.Cleanup(h.Close)
    return h,a,Target{Origin:"https://example.com",TabID:1,WindowID:2,DocumentID:"document-one"},&now
}
func call(h *Host,method string,p Params)(any,error){return h.Handle(context.Background(),Request{Version:1,ID:"test",Method:method,Params:p})}
func grant(t *testing.T,h *Host,a store.Account,target Target,candidate bool)Params{
    t.Helper();r,err:=call(h,"login.request",Params{AccountID:a.ID,Target:target,Candidate:candidate});if err!=nil{t.Fatal(err)};m:=r.(map[string]any)
    return Params{SessionID:m["sessionId"].(string),Permit:m["permit"].(string),Target:target}
}
func TestFillBoundConsumedAndReceipt(t *testing.T){
    h,a,target,now:=fixture(t);p:=grant(t,h,a,target,false)
    wrong:=p;wrong.Target.DocumentID="other";if _,err:=call(h,"fill.claim",wrong);err==nil{t.Fatal("different document accepted")}
    r,err:=call(h,"fill.claim",p);if err!=nil{t.Fatal(err)};if r.(map[string]any)["password"]!="synthetic-test-only"{t.Fatal("missing delivery")}
    if _,err=call(h,"fill.claim",p);err==nil{t.Fatal("replay accepted")}
    p.Status="filled";if _,err=call(h,"fill.result",p);err!=nil{t.Fatal(err)}
    *now=now.Add(time.Minute);if _,err=call(h,"fill.result",p);err==nil{t.Fatal("duplicate result refreshed idle")}
    if _,err=call(h,"login.confirm",p);err!=nil{t.Fatal(err)}
    saved,err:=h.Store.Account(a.ID);if err!=nil||saved.WebsiteState!="user-confirmed"{t.Fatal("confirmation not persisted")}
    b,_:=json.Marshal(h.List());if bytes.Contains(b,[]byte("synthetic-test-only"))||bytes.Contains(b,[]byte(p.Permit)){t.Fatal("secret in metadata")}
}
func TestExpiryAndAccountChange(t *testing.T){
    for _,mode:=range []string{"permit","idle","revision","remove","revoke"}{t.Run(mode,func(t *testing.T){
        h,a,target,now:=fixture(t);p:=grant(t,h,a,target,false)
        switch mode{case "permit":*now=now.Add(30*time.Second);case "idle":*now=now.Add(15*time.Minute);case "revision":next:=a;next.Revision++;next.WebsiteState="user-confirmed";if err:=h.Store.ReplaceAccount(a,next);err!=nil{t.Fatal(err)};case "remove":if err:=h.Store.RemoveAccount(a.ID,func(store.Account)error{return nil});err!=nil{t.Fatal(err)};case "revoke":h.Revoke(p.SessionID)}
        if _,err:=call(h,"fill.claim",p);err==nil{t.Fatal("invalid grant accepted")}
    })}
}
func TestCandidateRollbackAndPromotion(t *testing.T){
    h,a,target,_:=fixture(t);next:=a;next.Revision++;next.CandidateCredentialID="account:"+strings.Repeat("b",32);if err:=h.Store.ReplaceAccount(a,next);err!=nil{t.Fatal(err)};a=next
    p:=grant(t,h,a,target,true);if _,err:=call(h,"fill.claim",p);err!=nil{t.Fatal(err)};p.Status="filled";call(h,"fill.result",p)
    h.Confirm=func(context.Context,store.Account,string)error{return errors.New("cancel")}
    if _,err:=call(h,"login.confirm",p);err==nil{t.Fatal("cancel ignored")};saved,_:=h.Store.Account(a.ID);if saved!=a{t.Fatal("cancel changed selection")}
    h.Confirm=func(context.Context,store.Account,string)error{return nil};if _,err:=call(h,"login.confirm",p);err!=nil{t.Fatal(err)}
    saved,_=h.Store.Account(a.ID);if saved.CredentialID!=a.CandidateCredentialID||saved.CandidateCredentialID!=""{t.Fatal("candidate not selected")}
}
func TestCancelDuringNativeApproval(t *testing.T){
    h,a,target,_:=fixture(t);entered:=make(chan struct{});h.Password=func(ctx context.Context,_ store.Account,_,_ string,_ bool)([]byte,error){close(entered);<-ctx.Done();return nil,ctx.Err()}
    done:=make(chan error,1);go func(){_,err:=call(h,"login.request",Params{AccountID:a.ID,Target:target});done<-err}();<-entered
    if _,err:=call(h,"target.cancel",Params{Target:target});err!=nil{t.Fatal(err)}
    select{case err:=<-done:if err==nil{t.Fatal("canceled approval passed")};case <-time.After(time.Second):t.Fatal("approval was not canceled")}
    if len(h.List())!=0{t.Fatal("canceled lease retained")}
}
func TestControlUsesSameConnectionForListAndRevoke(t *testing.T){
    h,a,target,_:=fixture(t);p:=grant(t,h,a,target,false);closeControl,err:=h.Control(context.Background());if err!=nil{t.Fatal(err)};defer closeControl()
    paths,err:=filepath.Glob(filepath.Join(h.Store.Root,"website","*.sock"));if err!=nil||len(paths)!=1{t.Fatal("control socket missing")}
    c,err:=database.Dial(context.Background(),paths[0]);if err!=nil{t.Fatal(err)};defer c.Close()
    r,err:=c.Call(context.Background(),database.Request{Method:"list"});if err!=nil||len(r.Sessions)!=1{t.Fatalf("list: %v",err)}
    if _,err=c.Call(context.Background(),database.Request{Method:"revoke",SessionID:p.SessionID});err!=nil{t.Fatal(err)}
    if _,err=call(h,"fill.claim",p);err==nil{t.Fatal("revoked secret delivered")}
}
func TestFrameValidation(t *testing.T){
    for _,body:=range []string{`{"version":1,"requestId":"x","method":"hello","params":{},"secret":"x"}`,`{} {}`,`not-json`}{
        var b bytes.Buffer;binary.Write(&b,binary.LittleEndian,uint32(len(body)));b.WriteString(body);var q Request;if ReadFrame(&b,&q)==nil{t.Fatal("invalid frame accepted")}
    }
    var b bytes.Buffer;binary.Write(&b,binary.LittleEndian,uint32(MaxMessage+1));var q Request;if ReadFrame(&b,&q)==nil{t.Fatal("oversized frame accepted")}
    id:=strings.Repeat("a",32);if CheckExtensionOrigin("chrome-extension://"+id+"/",id)!=nil{t.Fatal("valid extension rejected")};if CheckExtensionOrigin("https://"+id+"/",id)==nil{t.Fatal("wrong caller accepted")}
}
func TestRegistrationRemovalAndAuditRedaction(t *testing.T){
    h,a,target,_:=fixture(t);registered:=true;h.Registered=func()bool{return registered};p:=grant(t,h,a,target,false)
    if _,err:=call(h,"fill.claim",p);err!=nil{t.Fatal(err)};registered=false
    if _,err:=call(h,"login.status",p);err==nil{t.Fatal("removed registration retained authority")}
    paths,_:=filepath.Glob(filepath.Join(h.Store.Root,"website","audit","*.jsonl"));if len(paths)!=1{t.Fatal("audit missing")}
    b,err:=os.ReadFile(paths[0]);if err!=nil{t.Fatal(err)}
    for _,secret:=range []string{"synthetic-test-only",p.Permit,a.User,target.Origin}{if bytes.Contains(b,[]byte(secret)){t.Fatal("sensitive data in audit")}}
}

func TestWebsiteExactDomainNoSSORelationship(t *testing.T){
    h,a,target,_:=fixture(t)
    for _,origin:=range []string{"https://login.example.com","https://other.example.com","https://example.com:8443","https://example.com.evil.test"}{
        other:=target;other.Origin=origin
        result,err:=call(h,"account.listForOrigin",Params{Target:other});if err!=nil{t.Fatal(err)}
        if len(result.(map[string]any)["accounts"].([]map[string]any))!=0{t.Fatal("account shared with another origin")}
        if _,err:=call(h,"login.request",Params{AccountID:a.ID,Target:other});err==nil{t.Fatal("cross-origin authorization accepted")}
    }
}

func TestHTTPFillCannotReuseHTTPSAccountOrPermit(t *testing.T){
    h,a,target,_:=fixture(t)
    httpTarget:=target;httpTarget.Origin="http://example.com"
    if _,err:=call(h,"login.request",Params{AccountID:a.ID,Target:httpTarget});err==nil{t.Fatal("HTTPS account released to HTTP")}
    b,err:=h.Store.PrepareWebsiteAccount("http://example.com/backend","synthetic","HTTP test");if err!=nil{t.Fatal(err)}
    if err=h.Store.RegisterWebsiteAccount(b);err!=nil{t.Fatal(err)}
    p:=grant(t,h,b,httpTarget,false);wrong:=p;wrong.Target=target
    if _,err=call(h,"fill.claim",wrong);err==nil{t.Fatal("cross-protocol permit accepted")}
    if _,err=call(h,"fill.claim",p);err!=nil{t.Fatal(err)}
    if _,err=call(h,"fill.claim",p);err==nil{t.Fatal("HTTP permit replay accepted")}
}
