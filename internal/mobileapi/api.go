// Package mobileapi is the wire contract. It has no device or SQL dependencies.
package mobileapi

import (
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
)

const Protocol=1
const Executable="bin/janus-mobile"
const Worker="resources/sqlite/worker-linux-arm64"
const MaxMessage=1<<20
var Methods=[]string{"device.list","device.profile","device.connect","device.pair","device.install","device.remove","device.rename","sqlite.spawn","sqlite.open","sqlite.close"}

type Call struct{
    Method string `json:"-"`
    ID string
    Name string
    Address,PairAddress,Platform string
    Target string
    App,Database,Mode string
    Readonly bool
    Refresh bool
    JSON bool
}
type Runner interface{
    Run(*cobra.Command,Call)([]janus.Device,error)
}
func Do(cmd *cobra.Command,r Runner,c Call)error{_,err:=r.Run(cmd,c);return err}

type Info struct{
    Protocol int
    Version,OS,Arch,WorkerSHA256 string
    Methods []string
}
type Request struct{
    RPC string `json:"jsonrpc"`
    ID string `json:"id"`
    Method string `json:"method"`
    Params Call `json:"params"`
}
type Failure struct{
    Code int `json:"code"`
    Message string `json:"message"`
}
type Response struct{
    RPC string `json:"jsonrpc"`
    ID string `json:"id"`
    Result *Result `json:"result,omitempty"`
    Error *Failure `json:"error,omitempty"`
}
type Result struct{
    Info *Info `json:"info,omitempty"`
    Devices []janus.Device `json:"devices,omitempty"`
}
