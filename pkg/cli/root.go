package cli

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "runtime"
    "sort"
    "strings"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/plugin"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/ssh"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/timing"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type managedSSH interface{
    ManagedTerminal(context.Context,janus.Profile,bool,bool)error
    ManagedSpawn(context.Context,[]string,bool)error
    ManagedPolicy(context.Context,janus.Profile)(string,error)
    ManageSSH(context.Context,janus.Profile,string,string)error
}

// Options supplies runtime adapters. Optional extensions are resolved by the official plugin manager.
type Options struct {
    Store store.Store
    Runtime janus.SSHRuntime
    Mobile mobileapi.Runner
    Providers []janus.DeviceProvider
    Extensions []func(*cobra.Command, janus.Runtime) error
}

func New(options Options) (*cobra.Command, error) {
    development,scope,borrowedSocket,err:=developmentEnvironment();if err!=nil{return nil,err}
    s := options.Store
    if development.Root!="" {if s.Root!=""||options.Runtime!=nil{return nil,errors.New("development environment conflicts with injected store/runtime")};s=development}
    if s.Root == "" { var err error; s, err = store.Default(); if err != nil { return nil, err } }
    r := options.Runtime
    if r == nil { r = &ssh.Runtime{Store:s,In:os.Stdin,Out:os.Stdout,Err:os.Stderr,CredentialNamespace:scope,AgentControlSocket:borrowedSocket,SeparateApprovals:runtime.GOOS=="darwin"&&scope==""} }
    managed,_:=r.(managedSSH)
    if native,ok:=options.Runtime.(*ssh.Runtime);ok&&native.Run!=nil{managed=nil}
    dbRuntime:=database.Runtime{Store:s,Namespace:scope}
    manager:=plugin.New(s.Root)
    mobileRuntime:=options.Mobile;if mobileRuntime==nil{mobileRuntime=manager}
    root := &cobra.Command{Use:"janus",Short:"Manage SSH, database and agent devices with Keychain credentials and reusable connections.",
        Long:"Janus Confidential CLI manages SSH, PostgreSQL, MySQL, mobile SQLite and remote agents. Passwords stay in macOS Keychain.",
        Example:"  janus spawn user@example.com -p 22\n  janus devices\n  janus connect",
        SilenceUsage:true,SilenceErrors:true,Version:metadata.Version}
    if runtime.GOOS=="linux"{
        root.Short="Manage Janus devices and authorized sessions."
        root.Long="Linux SSH terminals use the system Janus credential service. Each connection requires fresh authorization."
    }
    root.SetVersionTemplate(metadata.VersionText())
    root.SetFlagErrorFunc(flagError)
    root.CompletionOptions.DisableDefaultCmd = true
    version := &cobra.Command{Use:"version",Short:"Print the build version, release date and repository.",Args:cobra.NoArgs,Example:"  janus version",RunE:func(cmd *cobra.Command,args []string)error{_,err:=io.WriteString(cmd.OutOrStdout(),metadata.VersionText());return err}}
    root.AddCommand(version,skillCommand())
    if runtime.GOOS=="linux"||runtime.GOOS=="darwin"{approval:=approvalCommand();if managed!=nil{configureLinuxApproval(approval,s,managed)}else if runtime.GOOS=="darwin"{configureApproval(approval,s,r,dbRuntime)};root.AddCommand(approval)}
    root.AddCommand(&cobra.Command{Use:"__manpage",Hidden:true,Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{_,err:=io.WriteString(cmd.OutOrStdout(),Manpage());return err}})
    devices := &cobra.Command{Use:"devices",Short:"List saved SSH, PostgreSQL, MySQL and AI agent devices, optionally including mobile devices.",Long:"List device IDs, names, platform, type, reusable-connection and network status. Use --mobile to include Android, iOS and saved SQLite devices. Default: --list. JSON uses null for unknown. CONNECTED reports local session reuse. READY checks for a MySQL greeting, a PostgreSQL SSLRequest response or an SSH banner (also for A2X). Probes share a 1.5s budget and never authenticate or execute SQL.",Args:cobra.NoArgs,Example:"  janus devices\n  janus devices --mobile\n  janus devices --json"}
    var asJSON, asList, includeMobile bool
    devices.Flags().BoolVar(&includeMobile,"mobile",false,"Include Android, iOS and saved mobile SQLite devices")
    devices.Flags().BoolVar(&asJSON,"json",false,"Print JSON (null means unknown)")
    devices.Flags().BoolVar(&asList,"list",false,"Print the table (default)")
    devices.MarkFlagsMutuallyExclusive("json","list")
    devices.RunE = func(cmd *cobra.Command,args []string) error {
        rows,err:=s.List();if err!=nil{return err}
        result,err:=networkDevices(cmd.Context(),rows,r,dbRuntime);if err!=nil{return err}
        if runtime.GOOS=="darwin"{
            settings,e:=approvalTable(cmd.Context(),rows,scope)
            for i,p:=range rows{
                if e!=nil{result[i].Approval="unknown";continue}
                policy:=settings[p.ID]
                result[i].Approval=policy.Mode
                if !asJSON{result[i].Approval=approvalLabel(policy)}
            }
        }
        if managed!=nil{
            for i,p:=range rows{
                if p.DevicePlatform()!="terminal"||p.DeviceType()!="ssh"{continue}
                mode,e:=managed.ManagedPolicy(cmd.Context(),p)
                if e!=nil||mode==""{mode="unknown"}
                result[i].Approval=mode
            }
        }
        if includeMobile{
            extra,e:=mobileRuntime.Run(cmd,mobileapi.Call{Method:"device.list",JSON:asJSON});if e!=nil{return e}
            seen:=map[string]bool{}
            for _,p:=range rows{seen[displayID(p.ID)]=true}
            for _,p:=range extra{if seen[p.ID]{return errors.New("AMBIGUOUS_TARGET: conflicting saved device IDs")};seen[p.ID]=true}
            result=append(result,extra...)
        }
        for _,provider:=range options.Providers{extra,err:=provider.Devices(cmd.Context());if err!=nil{return err};result=append(result,extra...)}
        sort.SliceStable(result,func(i,j int)bool{return janus.PlatformOrder(result[i].Platform)<janus.PlatformOrder(result[j].Platform)})
        if asJSON{return json.NewEncoder(cmd.OutOrStdout()).Encode(result)}
        if len(result)==0{fmt.Fprintln(cmd.OutOrStdout(),"No devices saved. Add one with: janus spawn USER@HOST [-p PORT]");return nil}
        // Pad uncoloured values before adding ANSI so columns remain aligned.
        cells:=[][]string{{"ID","NAME","PLATFORM","TYPE","APPROVAL","CONNECTED","READY"}}
        color:=false;if f,ok:=cmd.OutOrStdout().(*os.File);ok{_,noColor:=os.LookupEnv("NO_COLOR");color=term.IsTerminal(int(f.Fd()))&&!noColor&&os.Getenv("TERM")!="dumb"}
        for _,d:=range result{
            if d.Platform=="android"||d.Platform=="ios"||d.Platform=="database"&&d.Type=="sqlite"{d.Approval="-"}
            cells=append(cells,[]string{d.ID,d.Name,d.Platform,d.Type,d.Approval,strings.ReplaceAll(status(d.Connected,false),"\ufe0e",""),strings.ReplaceAll(status(d.Ready,false),"\ufe0e","")})
        }
        // The text presentation selector has zero terminal width; add it after padding.
        text:=strings.ReplaceAll(displayTable(cells),"✔","✔︎");if color{text=strings.NewReplacer("✔︎","\x1b[32m✔︎\x1b[0m","✘","\x1b[31m✘\x1b[0m").Replace(text)}
        _,err=io.WriteString(cmd.OutOrStdout(),text);return err
    }
    root.AddCommand(devices,manager.Command(func()error{
        rows,err:=s.List();if err!=nil{return err}
        policies,err:=approvalTable(root.Context(),rows,scope);if err!=nil{return err}
        var blocked []string
        for _,p:=range rows{if v,ok:=policies[p.ID];ok&&v.Mode!="local"{blocked=append(blocked,p.ID+" ("+v.Mode+")")}}
        if len(blocked)>0{return fmt.Errorf("remote-approval plugin is required by %s; review janus approval show before removing",strings.Join(blocked,", "))}
        return nil
    }))
    var emptyAgent,exclusiveAgent,localSSH bool
    var shareMCP string
    selectProfile:=func(cmd *cobra.Command,args []string)(janus.Profile,error){
        timing.Mark("device_selection_start")
        defer timing.Mark("device_selection_complete")
        rows,err:=savedDevices(s)
        if err!=nil{return janus.Profile{},err}
        if len(args)>0{return resolve(rows,args[0])}
        if cmd.Name()=="connect" && (emptyAgent||cmd.Flags().Changed("mouse")) { filtered:=[]janus.Profile{};for _,p:=range rows{if p.IsAgent(){filtered=append(filtered,p)}};rows=filtered }
        return pickSavedDevice(cmd,rows,"Select device")
    }
    completeDevice:=func(cmd *cobra.Command,args []string,toComplete string)([]string,cobra.ShellCompDirective){
        if len(args)>0 && cmd.Name()!="disconnect" && cmd.Name()!="remove"{return nil,cobra.ShellCompDirectiveNoFileComp}
        var rows []janus.Profile;var err error
        if cmd.Name()=="profile"{
            onlyMobile,_:=cmd.Flags().GetBool("mobile")
            rows,_,err=profileDevices(s,onlyMobile)
        }else{rows,err=savedDevices(s)}
        if err!=nil{return nil,cobra.ShellCompDirectiveNoFileComp}
        out:=[]string{}
        for _,p:=range rows{if cmd.Name()=="connect" && (emptyAgent||cmd.Flags().Changed("mouse")) && !p.IsAgent(){continue};for _,v:=range []string{displayID(p.ID),p.Name}{if strings.HasPrefix(strings.ToLower(v),strings.ToLower(toComplete)){out=append(out,v)}}}
        return out,cobra.ShellCompDirectiveNoFileComp
    }
    adapters:=[]deviceConnectionAdapter{
        {platform:"database",kind:"sqlite",connect:func(cmd *cobra.Command,p janus.Profile)error{
            if emptyAgent||shareMCP!=""{return errors.New("agent options cannot be used with SQLite")}
            return mobileapi.Do(cmd,mobileRuntime,mobileapi.Call{Method:"sqlite.open",ID:p.ID})
        }},
        {platform:"database",kind:"postgresql",connect:func(cmd *cobra.Command,p janus.Profile)error{
            if emptyAgent||shareMCP!=""{return errors.New("Agent options cannot be used with PostgreSQL")}
            return connectPostgres(cmd,dbRuntime,p)
        }},
        {platform:"database",kind:"mysql",connect:func(cmd *cobra.Command,p janus.Profile)error{if emptyAgent||shareMCP!=""{return errors.New("Agent options cannot be used with MySQL")};return connectMySQL(cmd,dbRuntime,p)}},
        {platform:"terminal",kind:"ssh",connect:func(cmd *cobra.Command,p janus.Profile)error{
            if emptyAgent || shareMCP!="" {return errors.New("--empty and --share-mcp require an AI agent device")}
            if managed!=nil{return managed.ManagedTerminal(cmd.Context(),p,localSSH,false)}
            timing.Mark("runtime_ensure_start");err:=r.Ensure(cmd.Context(),p);timing.Mark("runtime_ensure_complete");if err!=nil{return err};return r.Attach(cmd.Context(),p)
        }},
        {platform:"a2x",kind:"",connect:func(cmd *cobra.Command,p janus.Profile)error{return connectAgent(cmd,s,r,p,emptyAgent,shareMCP)}},
    }
    var connectMobileDevices bool
    connectCommand:=&cobra.Command{Use:"connect [ID|NAME]",Short:"Connect using the saved device's platform and type.",Long:"Open an SSH terminal, PostgreSQL, MySQL or mobile SQLite session, or an A2X agent session through the device connection adapter. With no target, select from all devices; --empty filters the selector to AI agents and creates a new session. Agents resume a sole available session, always show a selector for multiple sessions, or create one when none exists.",Args:cobra.MaximumNArgs(1),Example:"  janus connect\n  janus connect server-name\n  janus connect --empty",ValidArgsFunction:completeDevice,RunE:func(cmd *cobra.Command,args []string)error{
        mouseSet:=cmd.Flags().Changed("mouse")
        if mouseSet{
            mouse,_:=cmd.Flags().GetString("mouse")
            if mouse!="auto"&&mouse!="local"&&mouse!="agent"{return errors.New("--mouse must be auto, local or agent")}
            if localSSH||connectMobileDevices||cmd.Flags().Changed("database"){return errors.New("--mouse requires an AI agent device")}
        }
        if localSSH&&(emptyAgent||exclusiveAgent||connectMobileDevices||shareMCP!=""||cmd.Flags().Changed("database")){return errors.New("--local-ssh requires an SSH terminal")}
        if exclusiveAgent{emptyAgent=true}
        if connectMobileDevices&&cmd.Flags().Changed("database"){return errors.New("--database requires a PostgreSQL or MySQL device")}
        if len(args)==1&&!connectMobileDevices{
            id,err:=s.DatabaseAlias(args[0]);if err!=nil{return err};if id!=""{args=[]string{id}}
        }
        if connectMobileDevices&&(emptyAgent||shareMCP!=""){return errors.New("--mobile cannot be combined with agent options")}
        if !localSSH&&!emptyAgent&&!mouseSet&&shareMCP==""{if handled,err:=mobileConnectSelection(cmd,s,mobileRuntime,args,connectMobileDevices,adapters);handled{return err}}
        p,err:=selectProfile(cmd,args);if err!=nil{return err};if !p.IsSQLite(){p,err=s.Get(p.ID);if err!=nil{return err}}
        if localSSH&&p.DeviceType()!="ssh"{return errors.New("--local-ssh requires an SSH terminal")}
        if mouseSet&&!p.IsAgent(){return errors.New("--mouse requires an AI agent device")}
        return connectDevice(cmd,p,adapters)
    }}
    connectCommand.Flags().StringP("database","d","","MySQL or PostgreSQL database for this connection (PostgreSQL discovers choices when omitted)")
    connectCommand.Flags().BoolVar(&exclusiveAgent,"exclusive",false,"Create an agent session with observe-only access for other connections")
    connectCommand.Flags().String("mouse","auto","Agent mouse: auto scroll, local selection or agent reporting (Ctrl-] then m to switch)")
    connectCommand.Flags().BoolVar(&emptyAgent,"empty",false,"Create a new agent session")
    connectCommand.Flags().StringVar(&shareMCP,"share-mcp","","Explicit local MCP stdio server and tool allowlist JSON (agent only)")
    connectCommand.RegisterFlagCompletionFunc("share-mcp",completeShareFile)
    connectCommand.Flags().BoolVar(&connectMobileDevices,"mobile",false,"Include Android and iOS devices in device selection")
    if managed!=nil{connectCommand.Flags().BoolVar(&localSSH,"local-ssh",false,"Select desktop authorization for an either-policy SSH device")}
    root.AddCommand(withCredentialInput(connectCommand))
    root.AddCommand(pairCommand(mobileRuntime),installCommand(mobileRuntime))
    addProfileCommands(root,s,r,dbRuntime,mobileRuntime,completeDevice)
    root.AddCommand(agentMachineCommand(s,r))
    root.AddCommand(bridgeCommand(s,r))
    root.AddCommand(withCredentialInput(credentialCommand(s,r,dbRuntime)))
    root.AddCommand(withCredentialInput(rotateCommand(s,r,dbRuntime)))
    root.AddCommand(browserCommand(s,scope))
    addMySQLCommands(root,dbRuntime)
    root.AddCommand(&cobra.Command{Use:"disconnect [ID|NAME ...]",Short:"Stop master reuse, preserving existing sessions.",Long:"Revoke active mobile SQLite sessions or stop SSH masters and database owners accepting new sessions. Existing SSH and interactive database sessions continue. With no devices, show the multi-select picker. Unmatched devices and operation failures do not stop the batch; print a summary and return a nonzero exit status if any fail.",Args:cobra.ArbitraryArgs,Example:"  janus disconnect\n  janus disconnect server-one server-two",ValidArgsFunction:completeDevice,RunE:func(cmd *cobra.Command,args []string)error{
        return runDeviceBatch(cmd,s,args,func(p janus.Profile)error{
            if p.IsSQLite(){return mobileapi.Do(cmd,mobileRuntime,mobileapi.Call{Method:"sqlite.close",ID:p.ID})}
            current,err:=s.Get(p.ID);if err!=nil{return err};if current.IsNetworkDatabase(){return dbRuntime.Disconnect(cmd.Context(),current)};return r.Disconnect(cmd.Context(),current)
        })
    }})
    root.AddCommand(&cobra.Command{Use:"remove [ID|NAME ...]",Short:"Remove devices or saved accounts.",Long:"Remove devices or accounts by ID or unique name. Selected devices are removed before selected accounts, regardless of selection order. Accounts still referenced by any remaining device are retained; include all referencing devices or remove them first. SQLite removal revokes sessions and forgets local metadata only. MySQL device removal retains its account. Removing the last PostgreSQL device for a login also removes its account and selected Keychain credential after approval. Account removal deletes its selected Keychain credential. SSH device removal preserves active connections. Mobile removal forgets only Janus device and Wi-Fi/IP history; native pairing and active connections remain. Rediscovered devices can appear again. With no arguments, select devices and accounts. Unmatched targets and failures do not stop the batch.",Args:cobra.ArbitraryArgs,Example:"  janus remove\n  janus remove server-one account-name",ValidArgsFunction:func(cmd *cobra.Command,args []string,prefix string)([]string,cobra.ShellCompDirective){out,directive:=completeDevice(cmd,args,prefix);accounts,_:=s.Accounts();for _,a:=range accounts{if strings.HasPrefix(a.Name,prefix){out=append(out,a.Name)}};mobileRows,_:=mobileHistoryProfiles(s);for _,p:=range mobileRows{if strings.HasPrefix(p.Name,prefix){out=append(out,p.Name)}};return out,directive},RunE:func(cmd *cobra.Command,args []string)error{
        rows,err:=savedDevices(s);if err!=nil{return err};accounts,err:=s.Accounts();if err!=nil{return err}
        removedAccounts:=map[string]bool{}
        for _,a:=range accounts{rows=append(rows,janus.Profile{ID:a.ID,Name:a.Name,Platform:"credential",Type:a.Provider,User:a.User,Host:a.Host,Port:a.Port})}
        mobileRows,err:=mobileHistoryProfiles(s);if err!=nil{return err};rows=append(rows,mobileRows...)
        return runTargetBatch(cmd,rows,args,func(p janus.Profile)error{
            if p.IsSQLite()||p.Platform=="android"||p.Platform=="ios"{return mobileapi.Do(cmd,mobileRuntime,mobileapi.Call{Method:"device.remove",ID:p.ID})}
            if p.Platform=="credential"&&removedAccounts[p.ID]{return nil}
            if p.Platform=="credential"{return s.RemoveAccount(p.ID,func(a store.Account)error{return database.DeleteCredential(cmd.Context(),a,dbRuntime.Namespace)})}
            unlock,err:=s.Lock(displayID(p.ID));if err!=nil{return err};defer unlock()
            if p.IsPostgreSQL(){
                return s.RemovePostgres(p.ID,func(a store.Account)error{
                    err:=database.DeleteCredential(cmd.Context(),a,dbRuntime.Namespace)
                    if err==nil{removedAccounts[a.ID]=true}
                    return err
                })
            }
            if managed!=nil&&p.DeviceType()=="ssh"{
                if err:=managed.ManageSSH(cmd.Context(),p,"remove","");err!=nil{return err}
                return s.Remove(p.ID,func(janus.Profile)error{return nil})
            }
            return s.Remove(p.ID,func(p janus.Profile)error{return r.DeleteCredential(cmd.Context(),p)})
        })
    }})
    root.AddCommand(&cobra.Command{Use:"rename ID|NAME NEW_NAME",Short:"Rename a device; names must be unique (case-insensitive).",Long:"Change only the saved display name, including for SQLite devices. The database filename, existing sessions and credentials are unchanged. Quote an existing name containing spaces. New name words are joined with a single space unless quoted.",Args:cobra.MinimumNArgs(2),Example:"  janus rename server-name 'Build Server'",ValidArgsFunction:completeDevice,RunE:func(cmd *cobra.Command,args []string)error{
        // Serialize name resolution and duplicate checks for both registries.
        unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock()
        rows,err:=savedDevices(s);if err!=nil{return err}
        p,err:=resolve(rows,args[0]);if err!=nil{return err}
        name:=strings.Join(args[1:]," ")
        for _,other:=range rows{
            if other.ID!=p.ID&&strings.EqualFold(other.Name,name){return fmt.Errorf("device name already exists: %s",name)}
        }
        if p.IsSQLite(){return mobileapi.Do(cmd,mobileRuntime,mobileapi.Call{Method:"device.rename",ID:p.ID,Name:name})}
        return s.RenameLocked(p.ID,name)
    }})
    spawn:=&cobra.Command{Use:"spawn [SSH options] USER@HOST\n  janus spawn sqlite [MOBILE_ID] [--app PACKAGE] [--database ID] [--mode auto|live|snapshot] [--readonly]\n  janus spawn postgresql USER@HOST [-p 5432] [-d NAME|--database NAME] [--ca FILE] [--tls auto|verify|disabled] [--no-client]\n  janus spawn mysql USER@HOST [-p PORT] [-d NAME|--database NAME] [--ca FILE] [--tls auto|verify|disabled] [--no-client]\n  janus spawn agent [USER@HOST|TERMINAL_ID|NAME] [-p PORT] [--agent-transport subsystem|stdio] [--instance NAME] [--type NAME] [--share-mcp FILE]",Short:"Register or reuse an SSH, PostgreSQL, MySQL, mobile SQLite or A2X agent device.",Long:"Register or reuse a device and open a session.\n\nSSH: pass SSH arguments directly, without an extra ssh word. New SSH devices are saved only after authentication and a successful master check. New sessions reuse that master.\nUse sqlite with the optional mobile-devices plugin to inspect an authorized mobile app database. Start read-only with --mode auto, live or snapshot.\nPostgreSQL: use postgresql, postgres or pg USER@HOST. Use -d NAME or --database NAME. If omitted, try the login role database, then postgres only if that database does not exist.\nMySQL: use mysql USER@HOST to register an account and device after successful authentication, then confirm whether to enter an interactive SQL session (Enter/y/yes enters; n/no exits). Use --no-client to skip the prompt and SQL client. New devices verify TLS first and ask before trusting a certificate or allowing plaintext. Existing devices reuse saved settings. Use --tls auto to try upgrading a saved plaintext device.\nAgent: use agent USER@HOST to connect to an A2X agent over SSH. Pass a terminal device ID or name, or omit the target to select an SSH terminal and reuse its account, host and port; an existing agent device follows connect.\n\nOptional SSH flags (OpenSSH passthrough):\n  -p PORT       SSH port (default: SSH configuration or 22)\n  -l USER       Login username\n  -i FILE       Identity file\n  -F FILE       SSH configuration file\n  -J HOST       Jump host\n  -o KEY=VALUE  SSH option; see ssh(1) for additional options\n\nOptional MySQL flags:\n  -p, --port PORT       MySQL port (default: 3306)\n  --database NAME       Initial database; omit to connect without selecting one\n  --ca FILE             PEM CA certificate (default: system trust)\n  --tls auto|verify|disabled TLS mode (default: auto, verify is strict, disabled is unencrypted)\n\nOptional agent flags:\n  -p, --port PORT                    SSH port (default: selected terminal port, otherwise 7263)\n  --agent-transport subsystem|stdio  Transport (default: subsystem; saved devices unchanged)\n  --instance NAME                    Instance route; omit to discover and select\n  --type NAME                        Expected agent type (not an instance route)\n  --share-mcp FILE                   Explicit local MCP tool allowlist JSON\n\n--input auto|gui|tty selects new password entry for SSH, MySQL and PostgreSQL. Remote interactive terminals use hidden input. Approval policy is unchanged. Run janus spawn mysql --help or janus spawn agent --help for connection options.",DisableFlagParsing:true,Example:"  janus spawn user@example.com -p 3233\n  janus spawn mysql user@db.example.com -p 3306\n  janus spawn mysql user@db.example.com --ca /path/to/ca.pem\n  janus spawn agent\n  janus spawn agent user@example.com -p 7263",ValidArgsFunction:completeSpawn}
    if managed!=nil{
        spawn.Use=strings.Replace(spawn.Use,"[SSH options] USER@HOST","[--local-ssh] USER@HOST [-p PORT]",1)
        spawn.Long=strings.Replace(spawn.Long,"SSH: pass SSH arguments directly, without an extra ssh word. New SSH devices are saved only after authentication and a successful master check. New sessions reuse that master.","SSH: choose phone or desktop approval, verify the server fingerprint and confirm the new password. Each terminal is authorized separately. For either-policy devices, --local-ssh selects desktop approval.",1)
        spawn.Example="  janus spawn user@example.com -p 22"
    }
    spawn.RunE=func(cmd *cobra.Command,args []string)error{
        args,input,err:=spawnInput(args);if err!=nil{return err}
        if len(args)==0 || (len(args)==1 && (args[0]=="--help"||args[0]=="-h")){return cmd.Help()}
        if err=setCredentialInput(cmd,input);err!=nil{return err}
        if args[0]=="agent" { return commandError("janus spawn agent",spawnAgent(cmd,s,r,args[1:])) }
        if args[0]=="sqlite" { return commandError("janus spawn sqlite",sqliteCommand(cmd,mobileRuntime,args[1:])) }
        if postgresAlias(args[0]){return spawnDatabase(cmd,dbRuntime,args[1:],"postgresql")}
        if args[0]=="mysql" { return spawnMySQL(cmd,dbRuntime,args[1:]) }
        if managed!=nil{
            local:=args[0]=="--local-ssh"
            if local{args=args[1:]}
            return managed.ManagedSpawn(cmd.Context(),args,local)
        }
        native,ok:=r.(*ssh.Runtime);if !ok{return errors.New("the selected runtime does not support SSH argument passthrough")}
        return native.Spawn(cmd.Context(),args)
    }
    root.AddCommand(spawn)
    if managed!=nil{
        for _,child:=range root.Commands(){
            switch child.Name(){
            case "remove":child.Long="Remove selected devices or accounts. Removing a Linux SSH device requires administrator confirmation and deletes its saved credential."
            case "rotate":child.Long="Verify a new password before replacing the saved credential. If verification fails, the old SSH credential stays active."
            case "credential":
                child.Long="Manage accounts. Use janus rotate ID to replace an SSH password or janus remove ID to forget an SSH device and its credential."
                child.Flags().Lookup("rotate").Usage="Verify and replace the saved credential"
                child.Flags().Lookup("remove").Usage="Remove an unreferenced account and its credential"
            case "disconnect":child.Long="End reusable connections. To close a Linux SSH terminal, exit its shell or revoke the session on your phone."
            }
        }
    }
    completion:=&cobra.Command{Use:"completion bash|zsh|fish",Hidden:true,Short:"Generate shell completion without querying devices.",Args:cobra.ExactValidArgs(1),ValidArgs:[]string{"bash","zsh","fish"},Example:"  janus completion zsh > ~/.zfunc/_janus",RunE:func(cmd *cobra.Command,args []string)error{
        switch args[0]{case "bash":_,err:=io.WriteString(cmd.OutOrStdout(),bashCompletion);return err;case "zsh":return root.GenZshCompletion(cmd.OutOrStdout());case "fish":return root.GenFishCompletion(cmd.OutOrStdout(),true)};return nil
    }}
    root.AddCommand(completion)
    root.AddCommand(upgrade.Command(manager.UpgradePlugins()...))
    for _,register:=range options.Extensions{if err:=register(root,r);err!=nil{return nil,err}}
    configureCommandHelp(root)
    return root,nil
}
func pickSavedDevice(cmd *cobra.Command,rows []janus.Profile,title string)(janus.Profile,error){
    if len(rows)==0{return janus.Profile{},errors.New("no matching devices; use janus spawn or janus spawn agent")}
    candidates:=make([]selector.Candidate,0,len(rows))
    for _,p:=range rows{candidates=append(candidates,selector.Candidate{Name:p.Name,Path:displayID(p.ID),Detail:deviceDetail(p)})}
    in,_:=cmd.InOrStdin().(*os.File)
    chosen,ok,err:=selector.SelectOne(cmd.Context(),in,cmd.ErrOrStderr(),selector.Prompt{Title:title,EmptySelectionNotice:"Select one device before confirming."},candidates)
    if err!=nil{return janus.Profile{},fmt.Errorf("device selector: %w; specify ID or NAME when non-interactive",err)}
    if !ok{return janus.Profile{},errors.New("device selection cancelled")}
    for _,p:=range rows{if displayID(p.ID)==chosen.Path{return p,nil}}
    return janus.Profile{},errors.New("selection no longer exists")
}
func deviceDetail(p janus.Profile)string{
    if p.Platform=="ios"||p.Platform=="android"{return p.Platform+" · "+p.Type}
    if p.IsSQLite(){return "database · sqlite"}
    return p.DeviceType()+" · "+store.Target(p)
}
func displayID(id string)string{return strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(id,"terminal:"),"agent:"),"database:")}
func resolve(rows []janus.Profile,q string)(janus.Profile,error){
    for _,p:=range rows{if strings.EqualFold(p.ID,q)||strings.EqualFold(displayID(p.ID),q){return p,nil}}
    var match *janus.Profile
    for i,p:=range rows{if strings.EqualFold(p.Name,q){if match!=nil{return janus.Profile{},errors.New("AMBIGUOUS_TARGET: specify device ID")};match=&rows[i]}}
    if match!=nil{return *match,nil}
    return janus.Profile{},fmt.Errorf("unknown device %q; run 'janus devices'",q)
}
func status(value *bool,color bool)string{
    if value==nil{return "-"};mark:="✘";code:="31";if *value{mark="✔︎";code="32"};if color{return "\x1b["+code+"m"+mark+"\x1b[0m"};return mark
}
