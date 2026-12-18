package mobilecli

import (
    "context"
    "errors"
    "os/exec"
    "slices"
    "testing"

    "github.com/spf13/cobra"
)

func TestShellExitPolicy(t *testing.T){
    if !slices.Equal(shellArgs("usb-target",true),[]string{"-s","usb-target","shell","-x"}){t.Fatal("interactive shell forwards remote exit status")}
    if !slices.Equal(shellArgs("usb-target",false),[]string{"-s","usb-target","shell"}){t.Fatal("script lost remote exit status")}
    // An adb client failure is still an error even when the remote status is disabled.
    err:=mobileProcess(context.Background(),&cobra.Command{},"/usr/bin/false",shellArgs("usb-target",true)...)
    var exit *exec.ExitError
    if !errors.As(err,&exit)||exit.ExitCode()!=1{t.Fatalf("client error lost: %v",err)}
}
