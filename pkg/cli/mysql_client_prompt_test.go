package cli

import (
    "bytes"
    "io"
    "strings"
    "testing"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/database"
)
func TestMySQLClientPrompt(t *testing.T){
    for _,tc:=range []struct{input string;enter bool}{{"\n",true},{"y\n",true},{"yes\n",true},{" YES \r\n",true},{"n\n",false},{"no\n",false},{"NO\n",false},{"wrong\nyes\n",true},{"",false}}{
        reader:=strings.NewReader(tc.input);cmd:=&cobra.Command{};var out bytes.Buffer;cmd.SetIn(reader);cmd.SetErr(&out)
        enter,err:=confirmMySQLClient(cmd,false);if err!=nil||enter!=tc.enter{t.Fatal("incorrect answer handling",tc.input,enter,err)}
        if !strings.Contains(out.String(),"[Y/n]"){t.Fatal("default not explained")}
    }
    reader:=strings.NewReader("yes\nSELECT 1;\n");cmd:=&cobra.Command{};cmd.SetIn(reader);cmd.SetErr(io.Discard)
    if enter,err:=confirmMySQLClient(cmd,false);err!=nil||!enter{t.Fatal(err)}
    remaining,_:=io.ReadAll(reader);if string(remaining)!="SELECT 1;\n"||cmd.InOrStdin()!=reader{t.Fatal("prompt consumed SQL or replaced stdin")}
}
func TestMySQLNoClientSkipsInputAndPrompt(t *testing.T){
    reader:=strings.NewReader("SELECT 1;\n");cmd:=&cobra.Command{};var out bytes.Buffer;cmd.SetIn(reader);cmd.SetErr(&out)
    enter,err:=confirmMySQLClient(cmd,true);if err!=nil||enter||out.Len()!=0||reader.Len()!=len("SELECT 1;\n"){t.Fatal("no-client read input or prompted")}
}
func TestMySQLNoClientFlagBeforeOrAfterTarget(t *testing.T){
    for _,args:=range [][]string{{"--no-client","fixture@db.example","--help"},{"fixture@db.example","--no-client","--help"}}{
        cmd:=&cobra.Command{};var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out)
        if err:=spawnMySQL(cmd,database.Runtime{},args);err!=nil{t.Fatal(err)}
        if !strings.Contains(out.String(),"--no-client")||!strings.Contains(out.String(),"Enter, y or yes"){t.Fatal("help missing behavior")}
    }
}

func TestMySQLTransportHelpAndCompletion(t *testing.T){
    cmd:=&cobra.Command{};var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out)
    if err:=spawnMySQL(cmd,database.Runtime{},[]string{"--help"});err!=nil{t.Fatal(err)}
    for _,want:=range []string{`default "auto"`,"--tls auto","--tls verify","--tls disabled","--ca"}{
        if !strings.Contains(out.String(),want){t.Fatalf("missing %s in MySQL help",want)}
    }
    modes,directive:=completeSpawn(cmd,[]string{"mysql","--tls"},"")
    if strings.Join(modes,",")!="auto,verify,disabled"||directive!=cobra.ShellCompDirectiveNoFileComp{t.Fatal("missing TLS choices")}
}
