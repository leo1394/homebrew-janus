// Package plugin manages the built-in allowlist of official extensions.
package plugin

import (
    "errors"
    "runtime"

    "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
    "github.com/spf13/cobra"
)

type extension struct{
    name,legacy string
    run func(*cobra.Command,string)error
}

func (m *Manager)UpgradePlugins()[]upgrade.Plugin{
    var plugins []upgrade.Plugin
    for _,p:=range []upgrade.Plugin{approvalplugin.UpgradePlugin(),m.mobileUpgrade()}{
        if p.Name!=""{plugins=append(plugins,p)}
    }
    return plugins
}

func (m *Manager)Command(removalGuard ...func()error)*cobra.Command{
    plugins:=[]extension{
        {"mobile-devices","mobile",m.manage},
        {"remote-approval","approval",func(cmd *cobra.Command,action string)error{
            var guard func()error
            if len(removalGuard)>0{guard=removalGuard[0]}
            return approvalplugin.Manage(cmd,action,guard)
        }},
    }
    root:=&cobra.Command{Use:"plugin",Short:"Manage official command and service plugins.",
        Long:"Manage optional plugins on this host.\n\n  mobile-devices   Manage Android and iOS devices and app SQLite databases from macOS.\n  remote-approval  Pair phones and receive remote decisions on macOS and Ubuntu.\n\nLocal approval is built into Janus Core."}
    // Accept the original names in scripts while offering only current names in completion.
    validate:=func(cmd *cobra.Command,args []string)error{
        for _,p:=range plugins{if args[0]==p.legacy{return nil}}
        return cobra.OnlyValidArgs(cmd,args)
    }
    for _,spec:=range [][2]string{
        {"list","Show local installation status."},{"info","Show version and protocol compatibility."},
        {"install","Install a verified plugin."},{"upgrade","Verify and activate the plugin matching this Core release."},
        {"rollback","Return to the previous verified version."},{"remove","Remove a plugin and retain its data."},
    }{
        sub:=&cobra.Command{Use:spec[0]+" mobile-devices|remote-approval",Short:spec[1],Args:cobra.MatchAll(cobra.ExactArgs(1),validate),RunE:func(cmd *cobra.Command,args []string)error{
            for _,p:=range plugins{
                if cmd.Name()=="list"{
                    if p.name=="mobile-devices"&&runtime.GOOS!="darwin"{continue}
                }else if args[0]!=p.name&&args[0]!=p.legacy{continue}
                if cmd.Flags().Changed("file")&&p.name!="remote-approval"{return errors.New("--file is only supported for a pinned remote-approval bundle")}
                if err:=p.run(cmd,cmd.Name());err!=nil{return err}
            }
            return nil
        }}
        if spec[0]=="list"{sub.Use="list";sub.Args=cobra.NoArgs}else{
            for _,p:=range plugins{sub.ValidArgs=append(sub.ValidArgs,p.name)}
        }
        if spec[0]=="install"||spec[0]=="upgrade"{sub.Flags().String("file","","Offline remote-approval executable pinned by this Core build")}
        root.AddCommand(sub)
    }
    return root
}
