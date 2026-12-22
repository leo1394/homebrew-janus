package cli

import (
    "errors"
    "strings"
    "regexp"
    "os"
    "strconv"
    "github.com/leo1394/homebrew-janus/internal/selector"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func savedDevices(s store.Store)([]janus.Profile,error){
    rows,err:=s.List();if err!=nil{return nil,err}
    targets,err:=mobileapi.Databases(s.Root);if err!=nil{return nil,err}
    ids:=map[string]bool{}
    for _,p:=range rows{ids[displayID(p.ID)]=true}
    for _,t:=range targets{
        if ids[displayID(t.ID)]{return nil,errors.New("AMBIGUOUS_TARGET: conflicting saved device IDs")}
        ids[displayID(t.ID)]=true
    }
    return append(rows,targets...),nil
}

func pairCommand(r mobileapi.Runner)*cobra.Command{
    var address,pairAddress,platform string
    cmd:=&cobra.Command{Use:"pair [ID|NAME]",Short:"Discover or restore a mobile device's wireless connection. Requires the mobile-devices plugin.",Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        call:=mobileapi.Call{Method:"device.pair",Address:address,PairAddress:pairAddress,Platform:platform}
        if len(args)>0{call.ID=args[0]}
        return mobileapi.Do(cmd,r,call)
    }}
    cmd.Flags().StringVar(&address,"address","","Explicit wireless connection IP:port")
    cmd.Flags().StringVar(&pairAddress,"pair-address","","Android initial pairing IP:port; asks for the code interactively")
    cmd.Flags().StringVar(&platform,"platform","","Limit discovery to android or ios")
    return cmd
}
func installCommand(r mobileapi.Runner)*cobra.Command{
    var target,device string
    cmd:=&cobra.Command{Use:"install",Short:"Install an app on a mobile device using Ferrie. Requires the mobile-devices plugin.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        return mobileapi.Do(cmd,r,mobileapi.Call{Method:"device.install",Target:target,ID:device})
    }}
    cmd.Flags().StringVar(&target,"target","","App package file or HTTP(S) download URL")
    cmd.Flags().StringVar(&device,"device","","Exact mobile device ID or unique name")
    return cmd
}

func sqliteCommand(cmd *cobra.Command,r mobileapi.Runner,args []string)error{
    var app,database,mode string
    var readonly bool
    sub:=&cobra.Command{Use:"sqlite [MOBILE_ID]",Short:"Inspect an authorized mobile SQLite database. Starts read-only.",
        Args:cobra.MaximumNArgs(1),SilenceUsage:true,SilenceErrors:true}
    sub.SetUsageTemplate(strings.ReplaceAll(sub.UsageTemplate(),"{{.UseLine}}","janus spawn {{.UseLine}}"))
    sub.SetOut(cmd.OutOrStdout());sub.SetErr(cmd.ErrOrStderr())
    sub.Flags().StringVar(&app,"app","","Android package or iOS bundle ID")
    sub.Flags().StringVar(&database,"database","","Registered database ID or unique file name")
    sub.Flags().StringVar(&mode,"mode","auto","auto, live or snapshot")
    sub.Flags().BoolVar(&readonly,"readonly",false,"Lock this session to read-only")
    sub.RunE=func(_ *cobra.Command,argv []string)error{
        call:=mobileapi.Call{Method:"sqlite.spawn",App:app,Database:database,Mode:mode,Readonly:readonly}
        if len(argv)>0{call.ID=argv[0]}
        return mobileapi.Do(cmd,r,call)
    }
    sub.SetArgs(args)
    return sub.ExecuteContext(cmd.Context())
}

var mobileUUID=regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-5[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

func mobileConnectSelection(cmd *cobra.Command,s store.Store,r mobileapi.Runner,args []string,include bool,adapters []deviceConnectionAdapter)(bool,error){
    if !include&&len(args)==0{return false,nil}
    rows,phones,err:=profileDevices(s,false);if err!=nil{return true,err}
    if len(args)>0{
        p,e:=resolveProfile(rows,phones,args[0])
        if e==nil{
            if _,ok:=phones[p.ID];ok{
                if cmd.Flags().Changed("database"){return true,errors.New("--database requires a network database")}
                return true,mobileapi.Do(cmd,r,mobileapi.Call{Method:"device.connect",ID:p.ID})
            }
            if !include{return false,nil}
            if !p.IsSQLite(){p,err=s.Get(p.ID);if err!=nil{return true,err}}
            return true,connectDevice(cmd,p,adapters)
        }
        if strings.Contains(e.Error(),"AMBIGUOUS_TARGET"){return true,e}
        if !include&&!mobileUUID.MatchString(args[0]){return false,nil}
        return true,mobileapi.Do(cmd,r,mobileapi.Call{Method:"device.connect",ID:args[0]})
    }
    devices,e:=r.Run(cmd,mobileapi.Call{Method:"device.list"});if e!=nil{return true,e}
    var choices []selector.Candidate
    var entries []janus.Profile
    seen:=map[string]bool{}
    for _,p:=range rows{
        if _,ok:=phones[p.ID];ok{continue}
        seen[displayID(p.ID)]=true
        choices=append(choices,selector.Candidate{Name:p.Name,Path:strconv.Itoa(len(entries)),Detail:displayID(p.ID)+" · "+p.DeviceType()})
        entries=append(entries,p)
    }
    for _,d:=range devices{
        if d.Platform!="ios"&&d.Platform!="android"{continue}
        if seen[d.ID]{return true,errors.New("AMBIGUOUS_TARGET: conflicting saved device IDs")};seen[d.ID]=true
        c:=selector.Candidate{Name:d.Name,Path:strconv.Itoa(len(entries)),Detail:d.ID+" · "+d.Platform+" · "+d.Type,Disabled:d.Ready==nil||!*d.Ready}
        if d.Platform=="ios"{c.Disabled=true;c.Detail+=" · interactive connections not supported"}
        choices=append(choices,c);entries=append(entries,janus.Profile{ID:d.ID,Platform:d.Platform})
    }
    if len(entries)==0{return true,errors.New("no matching devices; run janus devices --mobile")}
    picked,ok,e:=selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select device"},choices)
    if e!=nil{return true,e};if !ok{return true,errors.New("device selection cancelled")}
    i,e:=strconv.Atoi(picked.Path);if e!=nil||i<0||i>=len(entries){return true,errors.New("invalid device selection")}
    p:=entries[i]
    if p.Platform=="ios"||p.Platform=="android"{return true,mobileapi.Do(cmd,r,mobileapi.Call{Method:"device.connect",ID:p.ID})}
    if !p.IsSQLite(){p,err=s.Get(p.ID);if err!=nil{return true,err}}
    return true,connectDevice(cmd,p,adapters)
}
