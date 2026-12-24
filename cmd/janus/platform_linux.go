package main

import (
    "fmt"
    "os"

    "github.com/leo1394/homebrew-janus/internal/linuxssh"
)

func init(){
    if handled,err:=linuxssh.Dispatch(os.Args[1:]);handled{
        if err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
        os.Exit(0)
    }
}
