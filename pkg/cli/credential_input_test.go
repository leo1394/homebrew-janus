package cli

import (
    "bytes"
    "context"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestSpawnInputBoundaries(t *testing.T){
    for _,tc:=range []struct{args,mode,pass string}{
        {"--input tty alice@host -p 22","tty","alice@host -p 22"},
        {"alice@host -p 22 --input=gui","gui","alice@host -p 22"},
        {"--local-ssh --input=tty alice@host","tty","--local-ssh alice@host"},
        {"--input tty mysql a@db --database one","tty","mysql a@db --database one"},
        {"pg a@db --input gui -d one","gui","pg a@db -d one"},
        {"-p 22 alice@host python --input file","auto","-p 22 alice@host python --input file"},
        {"-i --input=gui alice@host -- input --input tty","auto","-i --input=gui alice@host -- input --input tty"},
        {"alice@host -- --input tty","auto","alice@host -- --input tty"},
        {"sqlite --input file","auto","sqlite --input file"},
    }{
        args,mode,err:=spawnInput(strings.Fields(tc.args))
        if err!=nil||mode!=tc.mode||strings.Join(args," ")!=tc.pass{t.Fatal(tc,mode,args,err)}
    }
    for _,bad:=range []string{"--input","--input=tty --input gui a@b"}{
        if _,_,err:=spawnInput(strings.Fields(bad));err==nil{t.Fatal("accepted",bad)}
    }
}

type agentInputRuntime struct{
    agentFake
    mode string
}
func(r *agentInputRuntime)AgentMFA(ctx context.Context,target janus.AgentMFATarget)([]byte,error){
    r.mode=credentialinput.Mode(ctx)
    return r.agentFake.AgentMFA(ctx,target)
}

func TestConnectAgentMFAInputMode(t *testing.T){
    t.Setenv("CI","1")
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")}
    p,_,err:=s.AddAgentType("alice","example.test",7263,"subsystem","codex");if err!=nil{t.Fatal(err)}
    for _,mode:=range []string{"gui","tty"}{
        r:=&agentInputRuntime{agentFake:agentFake{mfa:true}}
        cmd,err:=New(Options{Store:s,Runtime:r});if err!=nil{t.Fatal(err)}
        var out bytes.Buffer
        cmd.SetArgs([]string{"connect",p.ID,"--input",mode})
        cmd.SetIn(strings.NewReader("/exit\n"));cmd.SetOut(&out);cmd.SetErr(&out)
        err=cmd.Execute()
        if mode=="tty"{
            if err==nil||r.prompts!=0||len(r.seenProfiles)!=0{t.Fatal("CI reached interactive MFA")}
        }else if err!=nil||r.mode!=mode||r.prompts!=1{t.Fatal(err,r.mode,r.prompts)}
        if strings.Contains(out.String(),"fixture-code"){t.Fatal("MFA code exposed")}
    }
}

type inputRuntime struct{
    managedFixture
    mode string
}
func(m *inputRuntime)ManagedSpawn(ctx context.Context,args []string,local bool)error{
    m.mode=credentialinput.Mode(ctx)
    return m.managedFixture.ManagedSpawn(ctx,args,local)
}
func(m *inputRuntime)ManageSSH(ctx context.Context,p janus.Profile,op,mode string)error{
    m.mode=credentialinput.Mode(ctx)
    return m.managedFixture.ManageSSH(ctx,p,op,mode)
}

func TestCLIInputDoesNotSelectApproval(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"registry")}
    p,_,err:=s.Add("alice","example.test",22);if err!=nil{t.Fatal(err)}
    m:=&inputRuntime{managedFixture:managedFixture{mode:"remote"}}
    run:=func(args ...string)error{
        cmd,e:=New(Options{Store:s,Runtime:m});if e!=nil{t.Fatal(e)}
        var out bytes.Buffer
        cmd.SetArgs(args);cmd.SetOut(&out);cmd.SetErr(&out)
        return cmd.Execute()
    }
    for _,args:=range [][]string{
        {"spawn","--input","gui","alice@example.test","-p","22"},
        {"rotate",displayID(p.ID),"--input=gui"},
        {"credential","--rotate","--input","gui",displayID(p.ID)},
    }{
        m.mode=""
        if err:=run(args...);err!=nil||m.mode!="gui"||m.managedFixture.mode!="remote"{t.Fatal(args,err,m.mode)}
    }
    t.Setenv("CI","1")
    for _,args:=range [][]string{
        {"spawn","--input=tty","alice@example.test"},{"spawn","mysql","alice@example.test","--input","stdin"},
        {"connect","--input=pipe",displayID(p.ID)},{"rotate","--input=tty",displayID(p.ID)},
        {"credential","--add","iam","--input=tty"},
    }{
        m.mode=""
        if err:=run(args...);err==nil||m.mode!=""{t.Fatal("accepted unsafe option",args)}
    }
}
