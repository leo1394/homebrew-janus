package cli

import (
    "bytes"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/rivo/uniseg"
    "github.com/spf13/cobra"
)

type mobileTableRows struct{}
func(mobileTableRows)Run(_ *cobra.Command,_ mobileapi.Call)([]janus.Device,error){
    return []janus.Device{
        {ID:"one",Name:"Android",Platform:"android",Type:"usb"},
        {ID:"two",Name:"iPhone",Platform:"ios",Type:"wireless"},
        {ID:"three",Name:"Orders",Platform:"database",Type:"sqlite"},
    },nil
}

func TestMobileTableApprovalPlaceholder(t *testing.T){
    for _,flag:=range []string{"","--list","--json"}{
        cmd,err:=New(Options{Store:store.Store{Root:t.TempDir()},Mobile:mobileTableRows{}});if err!=nil{t.Fatal(err)}
        args:=[]string{"devices","--mobile"}
        if flag!=""{args=append(args,flag)}
        var out bytes.Buffer
        cmd.SetOut(&out);cmd.SetArgs(args)
        if err=cmd.Execute();err!=nil{t.Fatal(err)}
        if flag=="--json"{
            if strings.Contains(out.String(),`"approval"`){t.Fatal("table placeholder leaked into JSON")}
            continue
        }
        lines:=strings.Split(strings.TrimSpace(out.String()),"\n")
        if len(lines)!=4{t.Fatal("missing mobile rows")}
        for _,line:=range lines[1:]{
            if fields:=strings.Fields(line);len(fields)!=7||fields[4]!="-"{t.Fatalf("unexpected approval column: %q",line)}
        }
    }
}

func TestDeviceTableUsesTerminalColumns(t *testing.T){
    rows:=[][]string{{"ID","NAME","PLATFORM","TYPE","CONNECTED","READY"},{"one","Desktop","terminal","ssh","✘","✔"},{"two","测试的 iPhone","ios","wireless","✘","✘"},{"three","e\u0301 👩‍💻","android","usb","✔","✔"}}
    lines:=strings.Split(strings.TrimSuffix(displayTable(rows),"\n"),"\n")
    starts:=[]int{0,0,0,0,0,0}
    for i,row:=range rows{offset:=0;for col,cell:=range row{
        at:=strings.Index(lines[i][offset:],cell)+offset;if at<offset{t.Fatal("missing cell")}
        width:=uniseg.StringWidth(lines[i][:at]);if i==0{starts[col]=width}else if starts[col]!=width{t.Fatalf("row %d column %d starts at %d, want %d",i,col,width,starts[col])}
        offset=at+len(cell)
    }}
}
