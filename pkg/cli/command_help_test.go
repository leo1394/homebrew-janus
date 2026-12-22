package cli

import (
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestGroupedRootHelp(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"absent")}
    out,err:=execute(t,s,"--help");if err!=nil{t.Fatal(err)}
    groups:=[][]string{{"connect","devices","disconnect","plugin","profile","remove","rename","rotate","spawn"},{"agent","bridge","skill"},{"browser","credential","session"},{"install","pair"},{"help","upgrade","version"}}
    previous:=-1
    for g,group:=range groups{for i,name:=range group{
        index:=strings.Index(out,"\n  "+name+" ");if index<=previous{t.Fatalf("missing/out of order %s: %s",name,out)}
        if g>0&&i==0&&!strings.Contains(out[previous:index+1],"\n\n"){t.Fatalf("missing group separator before %s",name)}
        if i>0&&strings.Contains(out[previous:index+1],"\n\n"){t.Fatalf("unexpected group separator before %s",name)}
        if name=="install"||name=="pair"{
            line,_,_:=strings.Cut(out[index+1:],"\n")
            if !strings.Contains(line,"Requires the mobile-devices plugin."){t.Fatalf("missing plugin requirement: %s",line)}
        }
        previous=index
    }}
}
func TestUnknownNestedCommandsSuggestWithoutHelp(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"absent")}
    for _,tc:=range []struct{args []string;want string}{
        {[]string{"agent","a2a"},"a2x"},
        {[]string{"agent","grant","creat"},"create"},
        {[]string{"agent","session","discove"},"discover"},
        {[]string{"session","lis"},"list"},
    }{
        out,err:=execute(t,s,tc.args...)
        if err==nil||!strings.Contains(err.Error(),"unknown command")||!strings.Contains(err.Error(),"Did you mean")||!strings.Contains(err.Error(),tc.want)||strings.Contains(out,"Available Commands:"){t.Fatal(tc.args,out,err)}
    }
    for _,args:=range [][]string{{"agent"},{"agent","grant"},{"agent","session"},{"session"},{"agent","a2x","--help"}}{
        out,err:=execute(t,s,args...);if err!=nil||!strings.Contains(out,"Usage:"){t.Fatal(args,out,err)}
    }
}

func TestUnknownCommandConciseReport(t *testing.T){
    for _,args:=range [][]string{{"status"},{"kkk"},{"agent","a2a"},{"agent","grant","creat"}}{
        root,err:=New(Options{Store:store.Store{Root:filepath.Join(t.TempDir(),"absent")}});if err!=nil{t.Fatal(err)}
        var out strings.Builder;root.SetOut(&out);root.SetErr(&out);root.SetArgs(args)
        cmd,err:=root.ExecuteC();if err==nil{t.Fatal("accepted unknown command",args)};ReportError(cmd,err)
        text:=out.String()
        if !strings.Contains(text,"is not a janus")||!strings.Contains(text,"The most similar commands are:")||strings.Contains(text,"Details:")||strings.Contains(text,"Next steps:")||strings.Contains(text,"Failed at:"){t.Fatal(args,text)}
        if strings.Contains(text,"__"){t.Fatal("hidden command suggested",text)}
    }
}
