//go:build !darwin || janus_no_plugins

package plugin

import (
    "errors"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
)

type Manager struct{}
var unsupported=errors.New("MOBILE_PLUGIN_UNSUPPORTED: the mobile-devices plugin is disabled on this host")
func New(string)*Manager{return &Manager{}}
func (*Manager)mobileUpgrade()upgrade.Plugin{return upgrade.Plugin{}}
func (*Manager)manage(*cobra.Command,string)error{return unsupported}
func (*Manager)Run(*cobra.Command,mobileapi.Call)([]janus.Device,error){return nil,unsupported}
