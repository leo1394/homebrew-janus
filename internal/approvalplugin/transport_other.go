//go:build !linux && !darwin

package approvalplugin

import (
    "os"

    "github.com/spf13/cobra"
)

func ConfigureTransport(*cobra.Command){}

func LockAddress()(*os.File,error){return nil,ErrService}

func AutoPairRelay()bool{return false}
