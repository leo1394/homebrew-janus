package main

import (
    "os"
    "github.com/leo1394/homebrew-janus/pkg/cli"
)
func main(){
    root,err:=cli.New(cli.Options{})
    executed:=root
    if err==nil{executed,err=root.ExecuteC()}
    if err!=nil{
        cli.ReportError(executed,err)
        os.Exit(1)
    }
}
