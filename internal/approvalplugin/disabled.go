//go:build (!linux && !darwin) || janus_no_plugins

package approvalplugin

import (
    "context"
    "errors"
    "io"

    "github.com/leo1394/homebrew-janus/internal/upgrade"
    "github.com/spf13/cobra"
)

func UpgradePlugin()upgrade.Plugin{return upgrade.Plugin{}}
var OfflineSHA256 string
func Ready()error{return errors.New("APPROVAL_PLUGIN_UNSUPPORTED: service plugins are disabled on this host")}
func Render(context.Context,io.Writer,[]byte,bool)error{return Ready()}
func Manage(_ *cobra.Command,_ string,_ func()error)error{return Ready()}
