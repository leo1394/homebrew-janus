package plugin

import "github.com/spf13/cobra"

func (m *Manager)Command()*cobra.Command{
    root:=&cobra.Command{Use:"plugin",Short:"Manage the optional official mobile plugin."}
    for _,spec:=range [][2]string{
        {"list","Show local installation status."},{"info","Show installed version and protocol compatibility."},
        {"install","Download and verify Janus Mobile."},{"upgrade","Verify and activate the latest mobile plugin."},
        {"rollback","Return to the previous verified mobile version."},{"remove","Remove the plugin and preserve device records."},
    }{
        sub:=&cobra.Command{Use:spec[0]+" mobile",Short:spec[1],ValidArgs:[]string{"mobile"},Args:cobra.MatchAll(cobra.ExactArgs(1),cobra.OnlyValidArgs),RunE:func(cmd *cobra.Command,args []string)error{return m.manage(cmd,cmd.Name())}}
        if spec[0]=="list"{sub.Use="list";sub.ValidArgs=nil;sub.Args=cobra.NoArgs}
        root.AddCommand(sub)
    }
    return root
}
