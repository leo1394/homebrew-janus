package plugin

import (
    "bytes"
    "slices"
    "strings"
    "testing"
)

func TestPublicPluginNames(t *testing.T){
    m:=New(t.TempDir())
    for _,action:=range []string{"info","install","upgrade","rollback","remove"}{
        cmd,_,err:=m.Command().Find([]string{action})
        if err!=nil||cmd.Name()!=action{t.Fatalf("%s: %v",action,err)}
        if !slices.Equal(cmd.ValidArgs,[]string{"mobile-devices","remote-approval"}){t.Fatal(cmd.ValidArgs)}
        for _,name:=range []string{"mobile-devices","remote-approval","mobile","approval"}{
            if err:=cmd.ValidateArgs([]string{name});err!=nil{t.Fatal(action,name,err)}
        }
        for _,args:=range [][]string{nil,{"local"},{"mobile","approval"},{"mobile-device"}}{
            if cmd.ValidateArgs(args)==nil{t.Fatal("accepted",action,args)}
        }
    }
    for _,name:=range []string{"mobile-devices","mobile"}{
        cmd:=m.Command()
        cmd.SilenceErrors=true
        cmd.SilenceUsage=true
        cmd.SetArgs([]string{"install",name,"--file","unused"})
        if err:=cmd.Execute();err==nil||!strings.Contains(err.Error(),"remote-approval bundle"){t.Fatal("unexpected --file handling",name,err)}
    }
    var out bytes.Buffer
    cmd:=m.Command()
    cmd.SetOut(&out)
    cmd.SetArgs([]string{"--help"})
    if err:=cmd.Execute();err!=nil{t.Fatal(err)}
    for _,term:=range []string{"mobile-devices","remote-approval","Local approval is built into Janus Core"}{
        if !strings.Contains(out.String(),term){t.Fatal("missing plugin help",term)}
    }
}
