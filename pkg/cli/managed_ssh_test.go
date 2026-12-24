package cli

import (
    "bytes"
    "context"
    "errors"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type managedFixture struct{
    janus.SSHRuntime
    mode,op string
    deny bool
}

func(m *managedFixture)ManagedPolicy(context.Context,janus.Profile)(string,error){return m.mode,nil}
func(m *managedFixture)ManageSSH(_ context.Context,_ janus.Profile,op,mode string)error{
    if m.deny{return errors.New("denied")}
    if op=="policy"{m.mode=mode}
    m.op=op
    return nil
}
func(m *managedFixture)ManagedTerminal(_ context.Context,_ janus.Profile,local,fresh bool)error{
    if !local||fresh{return errors.New("wrong terminal selection")}
    m.op="connect"
    return nil
}
func(m *managedFixture)ManagedSpawn(_ context.Context,args []string,local bool)error{
    if local||strings.Join(args," ")!="alice@example.test -p 22"{return errors.New("wrong registration arguments")}
    m.op="spawn"
    return nil
}

func TestManagedDeviceCommands(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"devices")}
    p,_,err:=s.Add("alice","example.test",22);if err!=nil{t.Fatal(err)}
    m:=&managedFixture{mode:"remote"}
    run:=func(args ...string)string{
        t.Helper()
        cmd,e:=New(Options{Store:s,Runtime:m});if e!=nil{t.Fatal(e)}
        var out bytes.Buffer
        cmd.SetArgs(args);cmd.SetOut(&out);cmd.SetErr(&out)
        if e=cmd.Execute();(e!=nil)!=m.deny{t.Fatal(args,e,out.String())}
        return out.String()
    }
    run("spawn","alice@example.test","-p","22")
    if m.op!="spawn"{t.Fatal(m.op)}
    id:=displayID(p.ID)
    if out:=run("approval","show",id,"--json");!strings.Contains(out,`"mode":"remote"`){t.Fatal(out)}
    run("approval","set",id,"--mode","either")
    if m.mode!="either"{t.Fatal("policy not changed")}
    run("connect",id,"--local-ssh")
    if m.op!="connect"{t.Fatal(m.op)}
    run("rotate",id)
    if m.op!="rotate"{t.Fatal(m.op)}
    m.deny=true
    run("remove",id)
    if _,e:=s.Get(p.ID);e!=nil{t.Fatal("denied removal lost record")}
    m.deny=false
    run("remove",id)
    if _,e:=s.Get(p.ID);e==nil||m.op!="remove"{t.Fatal("removal incomplete")}
}
