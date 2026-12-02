package cli

import (
    "strings"
    "testing"

    "github.com/rivo/uniseg"
)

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
