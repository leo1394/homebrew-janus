package mobilecli

import (
    "context"
    "errors"
    "os/exec"
    "slices"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/spf13/cobra"
)

func TestIOSPairSuccess(t *testing.T){
    for _,tc:=range []struct{medium,label string}{{"wireless","Wireless"},{"usb","USB"},{"unknown","Unknown"}}{
        d:=mobile.Device{Name:"测试 iPhone",Platform:"ios",Transports:[]mobile.Transport{{Medium:tc.medium,State:"available"}}}
        want:="✓ iOS device connected successfully.\n  Device: 测试 iPhone\n  Transport: "+tc.label
        if got:=iosPairSuccess(d);got!=want{t.Fatalf("%s: got %q, want %q",tc.medium,got,want)}
    }
}

func TestShellExitPolicy(t *testing.T){
    if !slices.Equal(shellArgs("usb-target",true),[]string{"-s","usb-target","shell","-x"}){t.Fatal("interactive shell forwards remote exit status")}
    if !slices.Equal(shellArgs("usb-target",false),[]string{"-s","usb-target","shell"}){t.Fatal("script lost remote exit status")}
    // An adb client failure is still an error even when the remote status is disabled.
    err:=mobileProcess(context.Background(),&cobra.Command{},"/usr/bin/false",shellArgs("usb-target",true)...)
    var exit *exec.ExitError
    if !errors.As(err,&exit)||exit.ExitCode()!=1{t.Fatalf("client error lost: %v",err)}
}
