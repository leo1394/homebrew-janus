package ssh

import (
    "context"
    "errors"
    "net"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "sync"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)
func fixture(t *testing.T)(*Runtime,janus.Profile){
    t.Helper();root,err:=os.MkdirTemp("/private/tmp","jrt-");if err!=nil{t.Fatal(err)};t.Cleanup(func(){os.RemoveAll(root)})
    s:=store.Store{Root:root};p,_,err:=s.Add("alice","example.com",22);if err!=nil{t.Fatal(err)}
    if err:=store.SecureDir(filepath.Join(root,"ssh"));err!=nil{t.Fatal(err)}
    return &Runtime{Store:s,Helper:"/fixture/keychain"},p
}
func socket(t *testing.T,r *Runtime,p janus.Profile){t.Helper();l,err:=net.Listen("unix",r.path(p));if err!=nil{t.Fatal(err)};t.Cleanup(func(){l.Close()})}
func TestSSHApprovalUsesSelectedDeviceOnSharedMaster(t *testing.T){
    for _,kind:=range []string{"ssh","pi","codex","pending"}{
        t.Run(kind,func(t *testing.T){
            r,terminal:=fixture(t)
            if err:=r.Store.Rename(terminal.ID,"Build Host");err!=nil{t.Fatal(err)}
            selected:=terminal
            label,deviceKind:="Build Host","ssh"
            if kind=="pending"{
                probe,err:=r.Store.PrepareAgentDiscovery(terminal.User,terminal.Host,terminal.Port,"subsystem");if err!=nil{t.Fatal(err)}
                selected=probe
            }else if kind!="ssh"{
                agent,_,err:=r.Store.AddAgentType(terminal.User,terminal.Host,terminal.Port,"subsystem",kind);if err!=nil{t.Fatal(err)}
                selected=agent;label,deviceKind="测试 · "+kind,"agent"
                if err:=r.Store.Rename(agent.ID,label);err!=nil{t.Fatal(err)}
            }
            starts:=0
            r.Run=func(_ context.Context,args,env []string,tty bool)error{
                if env==nil{return nil}
                starts++
                fields:=map[string]string{}
                for _,entry:=range env{k,v,_:=strings.Cut(entry,"=");fields[k]=v}
                if fields["JANUS_SSH_HOST"]!=terminal.Host||fields["JANUS_SSH_USER"]!=terminal.User||fields["JANUS_SSH_PORT"]!="22"{t.Fatal("SSH target changed")}
                if kind=="pending"{
                    if fields["JANUS_SSH_DEVICE_NAME"]!=""||fields["JANUS_SSH_DEVICE_KIND"]!=""{t.Fatal("discovery inherited a different device name")}
                }else if fields["JANUS_SSH_DEVICE_NAME"]!=label||fields["JANUS_SSH_DEVICE_KIND"]!=deviceKind{t.Fatal("wrong approval device")}
                if strings.Contains(strings.Join(args," "),label){t.Fatal("display name leaked into arguments")}
                socket(t,r,terminal);return nil
            }
            var err error
            if kind=="ssh"{err=r.Ensure(context.Background(),selected)}else{_,err=r.agenuxRegistrationArguments(context.Background(),selected,kind=="pending")}
            if err!=nil||starts!=1{t.Fatal(starts,err)}
        })
    }
}
func TestIndependentAgentApproval(t *testing.T){
    r,terminal:=fixture(t)
    r.SeparateApprovals=true
    agent,_,err:=r.Store.AddAgentType(terminal.User,terminal.Host,terminal.Port,"subsystem","pi")
    if err!=nil{t.Fatal(err)}
    if r.path(agent)==r.path(terminal){t.Fatal("agent can reuse another device's authorization")}
    socket(t,r,terminal)
    starts:=0
    r.Run=func(_ context.Context,args,env []string,tty bool)error{
        if env==nil{return nil}
        if !strings.Contains(strings.Join(env,"\n"),"JANUS_SSH_DEVICE_ID="+agent.ID){t.Fatal("missing policy binding")}
        starts++
        socket(t,r,agent)
        return nil
    }
    if _,err=r.agenuxArguments(context.Background(),agent);err!=nil||starts!=1{t.Fatal(starts,err)}
}
func TestReuseDoesNotLaunchOrAuthorize(t *testing.T){
    r,p:=fixture(t);socket(t,r,p);calls:=0
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{calls++;if !strings.Contains(strings.Join(args," "),"-O check")||env!=nil{t.Fatal(args,env)};return nil}
    if err:=r.Ensure(context.Background(),p);err!=nil{t.Fatal(err)};if calls!=1{t.Fatal(calls)}
}
func TestDisconnectStopsNotExits(t *testing.T){
    r,p:=fixture(t);socket(t,r,p);calls:=[]string{}
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{calls=append(calls,strings.Join(args," "));return nil}
    if err:=r.Disconnect(context.Background(),p);err!=nil{t.Fatal(err)}
    if len(calls)!=2||!strings.Contains(calls[1],"-O stop")||strings.Contains(calls[1],"-O exit"){t.Fatal(calls)}
    if _,err:=r.Store.Get(p.ID);err!=nil{t.Fatal("disconnect removed device",err)}
}
func TestAttachmentCannotReauthenticate(t *testing.T){
    r,p:=fixture(t)
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{
        text:=strings.Join(args," ");for _,want:=range []string{"BatchMode=yes","ControlMaster=no","ProxyCommand=/usr/bin/false"}{if !strings.Contains(text,want){t.Fatal(args)}}
        if env!=nil||!terminal{t.Fatal(env,terminal)};return errors.New("master unavailable")
    }
    if err:=r.Attach(context.Background(),p);err==nil{t.Fatal("attachment failure hidden")}
}
func TestMasterUsesOnlyNativePasswordPrompt(t *testing.T){
    r,p:=fixture(t);calls:=0
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{
        calls++;text:=strings.Join(args," ")
        if calls==1{
            for _,want:=range []string{"-M -N -f","ControlPersist=7200","PreferredAuthentications=password","NumberOfPasswordPrompts=1"}{if !strings.Contains(text,want){t.Fatal(args)}}
            if !strings.Contains(strings.Join(env," "),"SSH_ASKPASS_REQUIRE=force"){t.Fatal(env)}
            socket(t,r,p)
        };return nil
    }
    if err:=r.Ensure(context.Background(),p);err!=nil{t.Fatal(err)};if calls!=2{t.Fatal(calls)}
}
func TestControlPathRefusesRegularFile(t *testing.T){r,p:=fixture(t);os.WriteFile(r.path(p),[]byte("not a socket"),0600);if _,err:=r.Connected(context.Background(),p);err==nil{t.Fatal("unsafe control path accepted")}}
func TestConcurrentEnsureCreatesOneMaster(t *testing.T){
    r,p:=fixture(t);created:=0
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{
        if strings.Contains(strings.Join(args," "),"-M -N -f"){created++;socket(t,r,p)}
        return nil
    }
    var wg sync.WaitGroup
    for i:=0;i<8;i++{wg.Add(1);go func(){defer wg.Done();if err:=r.Ensure(context.Background(),p);err!=nil{t.Error(err)}}()}
    wg.Wait();if created!=1{t.Fatal("duplicate masters",created)}
}

func TestMasterPassesIsolatedCredentialNamespace(t *testing.T){
    r,p:=fixture(t);r.CredentialNamespace=strings.Repeat("b",64)
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{
        if strings.Contains(strings.Join(args," "),"-M -N -f"){
            found:=false;for _,value:=range env{if value=="JANUS_SSH_NAMESPACE="+r.CredentialNamespace{found=true}}
            if !found{t.Fatal("missing isolated Keychain namespace",env)};socket(t,r,p)
        };return nil
    }
    if err:=r.Ensure(context.Background(),p);err!=nil{t.Fatal(err)}
}
func TestCredentialDeletionUsesExplicitNamespace(t *testing.T){
    r,p:=fixture(t);output:=filepath.Join(t.TempDir(),"namespace")
    helper:=filepath.Join(t.TempDir(),"helper")
    if err:=os.WriteFile(helper,[]byte("#!/bin/sh\nprintf '%s' \"$JANUS_SSH_NAMESPACE\" > \"$JANUS_TEST_NAMESPACE_FILE\"\n"),0700);err!=nil{t.Fatal(err)}
    r.Helper=helper;t.Setenv("JANUS_TEST_NAMESPACE_FILE",output);t.Setenv("JANUS_SSH_NAMESPACE","inherited-must-not-leak")
    for _,scope:=range []string{"",strings.Repeat("c",64)}{
        r.CredentialNamespace=scope
        if err:=r.DeleteCredential(context.Background(),p);err!=nil{t.Fatal(err)}
        data,err:=os.ReadFile(output);if err!=nil||string(data)!=scope{t.Fatal(string(data),err)}
    }
}

func TestPendingAgentMasterBeforeRegistration(t *testing.T){
    r,_:=fixture(t);p,pending,err:=r.Store.PrepareAgent("newuser","pending.example",7263,"subsystem","");if err!=nil||!pending{t.Fatal(p,err)}
    before,_:=r.Store.List();created:=0
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{if strings.Contains(strings.Join(args," "),"-M -N -f"){created++;socket(t,r,p)};return nil}
    if err:=r.ensureRegistration(context.Background(),p,nil,true);err!=nil{t.Fatal(err)}
    after,_:=r.Store.List();if created!=1||len(after)!=len(before){t.Fatal("pending master registered device",created,after)}
    saved,err:=r.Store.RegisterAuthenticatedAgent(p,true,"instance","opencode","");if err!=nil{t.Fatal(err)}
    if r.path(saved)!=r.path(p){t.Fatal("master identity changed on registration")}
    if err:=r.Ensure(context.Background(),saved);err!=nil{t.Fatal(err)};if created!=1{t.Fatal("registered device reauthenticated SSH")}
    if err:=r.ensureRegistration(context.Background(),saved,nil,true);err==nil{t.Fatal("pending path accepted registered identity")}
}
func TestPendingBorrowedMasterIsNeverStopped(t *testing.T){
    r,p:=fixture(t);r.AgentControlSocket="/fixture/borrowed"
    r.Run=func(context.Context,[]string,[]string,bool)error{t.Fatal("borrowed master controlled");return nil}
    if err:=r.DiscardPendingAgent(context.Background(),p);err!=nil{t.Fatal(err)}
}
