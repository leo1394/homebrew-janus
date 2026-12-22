package cli

import (
    "errors"
    "io"
    "net"
    "os"
    "runtime"
    "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/spf13/cobra"
)

func remoteApprovalSession(cmd *cobra.Command)error{
    if cmd.Flags().Changed("idle-timeout"){return errors.New("remote lease limits are managed by the service")}
    if runtime.GOOS=="linux"{if _,err:=os.Stat("/usr/local/libexec/janus-approval.plugin");os.IsNotExist(err){return approvalplugin.Missing}}
    c,err:=net.DialUnix("unix",nil,&net.UnixAddr{Net:"unix",Name:"/run/janus-approval.sock"})
    if err!=nil{return errors.New("remote approval service unavailable")}
    defer c.Close()
    go func(){_,_=io.Copy(c,cmd.InOrStdin());c.CloseWrite()}()
    _,err=io.Copy(cmd.OutOrStdout(),c)
    return err
}
