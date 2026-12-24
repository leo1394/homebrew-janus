package cli

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "runtime"
    "slices"
    "strconv"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type approvalSettings struct{
    Mode string `json:"mode"`
    Threshold int `json:"threshold"`
    Approvers []string `json:"approvers"`
}
type policyResponse struct{
    Policies map[string]approvalSettings `json:"policies"`
    Phones []string `json:"phones"`
    PhoneDetails []approverInfo `json:"phoneDetails"`
    Primary *bool `json:"primary"`
    Error string `json:"error"`
}

func validApproval(mode string,threshold int)bool{
    switch mode{
    case "local","either","remote","both":return threshold==0
    case "quorum":return threshold>=2&&threshold<=16
    }
    return false
}

var errApprovalAddress=approvalplugin.ErrAddress
var errApprovalService=approvalplugin.ErrService

var errApprovalOwner=errors.New("macOS owner verification")
var errApprovalStorage=errors.New("approval policy storage")
var errApprovalQuorum=errors.New("quorum requires 2 to 16 distinct paired phones; check janus approval approvers")

func needsApprovalAddress(request map[string]any)bool{
    op,mode:=request["op"],request["mode"]
    return op=="set"&&mode!="local"||op=="phones"&&mode=="quorum"
}

// The signed helper owns the policy and local owner confirmation. Never accept
// policy values from the registry, command environment or approval relay.
func policyCall(ctx context.Context,request map[string]any)(policyResponse,error){
    var result policyResponse
    if runtime.GOOS!="darwin"{return result,errors.New("per-device approval requires the macOS native helper")}
    if needsApprovalAddress(request){
        lock,err:=approvalplugin.LockAddress()
        if err!=nil{return result,err}
        defer lock.Close()
    }
    helper,err:=database.HelperPath();if err!=nil{return result,err}
    b,err:=json.Marshal(request);if err!=nil||len(b)>262144{return result,errors.New("invalid approval request")}
    ctx,cancel:=context.WithTimeout(ctx,190*time.Second);defer cancel()
    c:=exec.CommandContext(ctx,helper,"--approval-policy")
    c.Stdin=bytes.NewReader(b)
    out,err:=c.Output()
    if ctx.Err()!=nil{return result,fmt.Errorf("%w: helper interrupted; verify saved settings with janus approval show",errApprovalStorage)}
    // The existing Keychain unlock path exits before returning policy JSON.
    // Forward only its public error category, never helper output.
    var exit *exec.ExitError
    if errors.As(err,&exit){
        for _,code:=range []string{"KEYCHAIN_LOCKED","KEYCHAIN_UNLOCK_CANCELLED","KEYCHAIN_UNLOCK_TIMEOUT","KEYCHAIN_INTERACTION_REQUIRED","KEYCHAIN_AUTH_DENIED","KEYCHAIN_UNLOCK_FAILED"}{
            if bytes.Contains(exit.Stderr,[]byte("["+code+"]")){return result,fmt.Errorf("login Keychain unlock did not complete [%s]",code)}
        }
    }
    if err!=nil||json.Unmarshal(out,&result)!=nil{return result,fmt.Errorf("%w: cannot verify the signed helper response",errApprovalStorage)}
    switch result.Error{
    case "":return result,nil
    case "declined":return result,fmt.Errorf("%w cancelled or denied; settings unchanged",errApprovalOwner)
    case "unavailable":return result,fmt.Errorf("%w unavailable in this session; settings unchanged",errApprovalOwner)
    case "cancelled":return result,fmt.Errorf("%w cancelled; settings unchanged",errApprovalOwner)
    case "timeout":return result,fmt.Errorf("%w timed out; settings unchanged",errApprovalOwner)
    case "denied":return result,fmt.Errorf("%w failed for the current Mac account; settings unchanged",errApprovalOwner)
    case "unpaired":return result,approvalplugin.ErrPairing
    case "insufficient":return result,errApprovalQuorum
    case "partial":return result,fmt.Errorf("%w: could not restore every device after a write failure; inspect each selected device",errApprovalStorage)
    case "invalid":return result,errors.New("invalid approval mode, threshold or approver selection")
    default:return result,fmt.Errorf("%w: cannot verify or save the device policy",errApprovalStorage)
    }
}

func approvalTable(ctx context.Context,rows []janus.Profile,namespace string)(map[string]approvalSettings,error){
    return readApprovals(ctx,rows,namespace,"")
}
func readApprovals(ctx context.Context,rows []janus.Profile,namespace,input string)(map[string]approvalSettings,error){
    ids:=make([]string,0,len(rows))
    for _,p:=range rows{if !p.IsSQLite(){ids=append(ids,p.ID)}}
    if len(ids)==0{return map[string]approvalSettings{},nil}
    result,err:=policyCall(ctx,map[string]any{"op":"show","ids":ids,"namespace":namespace,"input":input})
    if err!=nil{return nil,err}
    for _,id:=range ids{
        v:=result.Policies[id]
        if !validApproval(v.Mode,v.Threshold){return nil,errors.New("invalid device policy")}
    }
    return result.Policies,nil
}

func approvalLabel(v approvalSettings)string{
    if v.Mode=="quorum"{return fmt.Sprintf("quorum %d/%d",v.Threshold,len(v.Approvers))}
    if v.Mode==""{return "—"}
    return v.Mode
}

func chooseApproval(cmd *cobra.Command,title string,choices []selector.Candidate)(string,error){
    in,_:=cmd.InOrStdin().(*os.File)
    selected,ok,err:=selector.SelectOne(cmd.Context(),in,cmd.ErrOrStderr(),selector.Prompt{Title:title},choices)
    if err!=nil{return "",err}
    if !ok{return "",errors.New("approval selection cancelled")}
    return selected.Path,nil
}

func approvalDevices(cmd *cobra.Command,rows []janus.Profile,args []string,many bool)([]janus.Profile,error){
    var available []janus.Profile
    for _,p:=range rows{if !p.IsSQLite(){available=append(available,p)}}
    if len(args)>0{
        var selected []janus.Profile
        seen:=map[string]bool{}
        for _,q:=range args{
            p,err:=resolve(rows,q);if err!=nil{return nil,err}
            if p.IsSQLite(){return nil,errors.New("mobile SQLite does not use a saved host credential")}
            if !seen[p.ID]{seen[p.ID]=true;selected=append(selected,p)}
        }
        return selected,nil
    }
    if !many{
        p,err:=pickSavedDevice(cmd,available,"Select approval device");if err!=nil{return nil,err}
        return []janus.Profile{p},nil
    }
    if len(available)==0{return nil,errors.New("no devices support approval policies")}
    options:=make([]selector.Candidate,0,len(available))
    for _,p:=range available{options=append(options,selector.Candidate{Name:p.Name,Path:displayID(p.ID),Detail:deviceDetail(p)})}
    in,_:=cmd.InOrStdin().(*os.File)
    choices,ok,err:=selector.SelectMany(cmd.Context(),in,cmd.ErrOrStderr(),selector.Prompt{Title:"Select approval devices",EmptySelectionNotice:"Select one or more devices."},options)
    if err!=nil{return nil,fmt.Errorf("device selector: %w; specify device IDs or names",err)}
    if !ok||len(choices)==0{return nil,errors.New("approval selection cancelled")}
    var selected []janus.Profile
    for _,choice:=range choices{
        p,e:=resolve(available,choice.Path);if e!=nil{return nil,e}
        selected=append(selected,p)
    }
    return selected,nil
}

type phoneAvailability struct{count int;single,quorum string}

func approvalPhones(ctx context.Context,approvers []string)phoneAvailability{
    roster,e:=policyCall(ctx,map[string]any{"op":"phones","mode":"quorum"})
    reason:=""
    switch{
    case errors.Is(e,approvalplugin.Missing):reason="Run janus plugin install remote-approval"
    case errors.Is(e,errApprovalAddress):reason="Set up: sudo janus approval transport set"
    case errors.Is(e,approvalplugin.ErrPairing):reason="Pair first: janus approval pair"
    case e!=nil:reason="Check: janus approval transport show"
    case len(roster.Phones)==0:reason="Pair first: janus approval pair"
    }
    if reason!=""{return phoneAvailability{single:reason,quorum:reason}}
    a:=phoneAvailability{count:len(roster.Phones)}
    if len(approvers)>0{
        a.count=len(approvers)
        if a.count>1{a.single="Select one phone with --approvers"}
    }else if roster.Primary!=nil&&!*roster.Primary{a.single="Pair primary: janus approval pair"}
    if a.count<2{a.quorum="Pair at least two phones: janus approval pair"}
    if a.count>16{a.quorum="Select up to 16 phones with --approvers"}
    return a
}

func approvalChoices(current string,phones phoneAvailability,linux bool)[]selector.Candidate{
    rows:=[][2]string{{"local","This Mac only"},{"remote","Phone only"},{"either","Mac or phone, first response"},{"both","Mac and phone"},{"quorum","Phone quorum"}}
    if linux{rows=[][2]string{{"local","Desktop only"},{"remote","Phone only"},{"either","Phone or desktop"},{"both","Desktop and phone"}}}
    var choices []selector.Candidate
    for _,row:=range rows{
        mode,label:=row[0],row[1]
        if mode==current{label+=" · current"}
        reason:=phones.single
        if mode=="local"{reason=""}else if mode=="quorum"{reason=phones.quorum}
        choices=append(choices,selector.Candidate{Name:label,Path:mode,Detail:reason,Disabled:reason!="",DisabledReason:reason})
    }
    return choices
}

func approvalTitle(devices []janus.Profile,values map[string]approvalSettings)(string,string){
    current:=values[devices[0].ID].Mode
    if len(devices)==1{return devices[0].Name+" · Approval mode",current}
    title:=fmt.Sprintf("%d devices · Approval mode",len(devices))
    for _,p:=range devices{if values[p.ID].Mode!=current{return title+" · mixed policies",""}}
    return title,current
}

func approvalLock(p janus.Profile)string{
    if !p.IsNetworkDatabase(){return displayID(p.ID)}
    if p.IsPostgreSQL(){return p.Type+"-owner-"+p.ID}
    return p.Type+"-owner"
}

// Lock shared MySQL owners once and always acquire locks in the same order.
func changeApprovals(ctx context.Context,s store.Store,ssh janus.SSHRuntime,db database.Runtime,devices []janus.Profile,mode string,threshold int,approvers []string,input string)(map[string]approvalSettings,error){
    var locks []string
    for _,p:=range devices{locks=append(locks,approvalLock(p))}
    slices.Sort(locks)
    for _,name:=range slices.Compact(locks){unlock,e:=s.Lock(name);if e!=nil{return nil,e};defer unlock()}
    var targets []map[string]string
    for _,p:=range devices{
        fresh,e:=s.Get(p.ID);if e!=nil||fresh!=p{return nil,errors.New("device changed; select again")}
        var live bool
        if p.IsNetworkDatabase(){live,e=db.Connected(ctx,p)}else{live,e=ssh.Connected(ctx,p)}
        if e!=nil{return nil,e}
        if live{return nil,fmt.Errorf("disconnect %s before changing its approval policy; settings unchanged",p.Name)}
        kind:="ssh";if p.IsAgent(){kind="agent"}else if p.IsNetworkDatabase(){kind=p.Type}
        targets=append(targets,map[string]string{"id":p.ID,"name":p.Name,"kind":kind,"binding":p.User+"@"+strings.ToLower(p.Host)+":"+strconv.Itoa(p.Port)})
    }
    if approvers==nil{approvers=[]string{}}
    reply,e:=policyCall(ctx,map[string]any{"op":"set","devices":targets,"namespace":db.Namespace,"input":input,
        "mode":mode,"threshold":threshold,"approvers":approvers})
    if e!=nil{return nil,e}
    for _,p:=range devices{v:=reply.Policies[p.ID];if v.Mode!=mode||v.Threshold!=threshold{return nil,fmt.Errorf("%w: policy change not confirmed for %s",errApprovalStorage,p.Name)}}
    return reply.Policies,nil
}

func printApprovals(cmd *cobra.Command,devices []janus.Profile,values map[string]approvalSettings,jsonOut,linux bool)error{
    var rows []map[string]any
    for _,p:=range devices{
        v:=values[p.ID]
        if jsonOut{
            row:=map[string]any{"id":displayID(p.ID),"name":p.Name,"mode":v.Mode}
            if !linux{row["threshold"]=v.Threshold;row["approvers"]=v.Approvers}
            rows=append(rows,row);continue
        }
        fmt.Fprintf(cmd.OutOrStdout(),"Device    %s (%s)\nApproval  %s\n",p.Name,displayID(p.ID),approvalLabel(v))
        for _,a:=range v.Approvers{fmt.Fprintln(cmd.OutOrStdout(),"Approver ",a)}
    }
    if !jsonOut{return nil}
    enc:=json.NewEncoder(cmd.OutOrStdout())
    if len(rows)==1{return enc.Encode(rows[0])}
    return enc.Encode(rows)
}

func configureApproval(parent *cobra.Command,s store.Store,ssh janus.SSHRuntime,db database.Runtime){
    parent.AddCommand(approversCommand(s))
    configurePolicies(parent,s,ssh,db,nil)
}

func configureLinuxApproval(parent *cobra.Command,s store.Store,manager managedSSH){
    configurePolicies(parent,s,nil,database.Runtime{},manager)
}

// Linux uses a private service socket. Check only public installation metadata
// here. The privileged Janus worker verifies the pairing when saving the policy.
func linuxPhoneOptions(ctx context.Context)phoneAvailability{
    pin,err:=os.Lstat("/etc/janus-approval/trusted-phone")
    if err!=nil||!pin.Mode().IsRegular()||pin.Size()!=65{return phoneAvailability{single:"Set up phone pairing first (--mode remote)"}}
    check,stop:=context.WithTimeout(ctx,2*time.Second);defer stop()
    if exec.CommandContext(check,"/usr/bin/systemctl","is-active","--quiet","janus-approval.service").Run()!=nil{
        return phoneAvailability{single:"Start janus-approval.service first"}
    }
    return phoneAvailability{count:1}
}

func configurePolicies(parent *cobra.Command,s store.Store,ssh janus.SSHRuntime,db database.Runtime,manager managedSSH){
    linux:=manager!=nil
    for _,op:=range []string{"show","set","policy"}{
        var mode,input string
        var threshold int
        var jsonOut bool
        var approvers []string
        use:=op+" [ID|NAME]"
        if op=="set"{use+=" ..."}
        short:=map[string]string{"show":"Show a device's connection approval policy.","set":"Change connection approval for one or more devices. Phone modes require setup and pairing.","policy":"Show the policy, or set it with --mode."}[op]
        sub:=&cobra.Command{Use:use,Short:short,Args:func(cmd *cobra.Command,args []string)error{
            if op=="set"{return nil};return cobra.MaximumNArgs(1)(cmd,args)
        },RunE:func(cmd *cobra.Command,args []string)error{
            changing:=op=="set"||cmd.Flags().Changed("mode")
            if !changing&&(cmd.Flags().Changed("threshold")||len(approvers)>0||cmd.Flags().Changed("input")){return errors.New("use --mode with policy changes")}
            if !linux&&changing{
                switch input{
                case "tty":
                    if credentialinput.Resolve(input)!=credentialinput.TTY{return fmt.Errorf("%w unavailable: use a private foreground terminal, outside CI and agent sessions",errApprovalOwner)}
                case "gui":
                    if !cmd.Flags().Changed("input")&&(os.Getenv("SSH_TTY")!=""||os.Getenv("SSH_CONNECTION")!=""||os.Getenv("SSH_CLIENT")!=""){
                        return fmt.Errorf("%w requires explicit --input tty over SSH or --input gui for the Mac desktop",errApprovalOwner)
                    }
                default:return errors.New("--input must be gui or tty")
                }
            }
            rows,err:=s.List();if err!=nil{return err}
            if linux{
                var devices []janus.Profile
                for _,p:=range rows{if p.DevicePlatform()=="terminal"&&p.DeviceType()=="ssh"{devices=append(devices,p)}}
                rows=devices
            }
            devices,err:=approvalDevices(cmd,rows,args,op=="set");if err!=nil{return err}
            values:=map[string]approvalSettings{}
            if linux{
                for _,p:=range devices{
                    current,e:=manager.ManagedPolicy(cmd.Context(),p);if e!=nil{return e}
                    if current==""{return fmt.Errorf("SSH policy not confirmed for %s",p.Name)}
                    values[p.ID]=approvalSettings{Mode:current}
                }
            }else{
                values,err=readApprovals(cmd.Context(),devices,db.Namespace,input);if err!=nil{return err}
            }
            if !changing{return printApprovals(cmd,devices,values,jsonOut,linux)}
            if !cmd.Flags().Changed("mode"){
                var phones phoneAvailability
                if linux{phones=linuxPhoneOptions(cmd.Context())}else{phones=approvalPhones(cmd.Context(),approvers)}
                title,current:=approvalTitle(devices,values)
                mode,err=chooseApproval(cmd,title,approvalChoices(current,phones,linux));if err!=nil{return err}
                if mode=="quorum"&&!cmd.Flags().Changed("threshold"){
                    var choices []selector.Candidate
                    for i:=2;i<=phones.count;i++{choices=append(choices,selector.Candidate{Name:fmt.Sprintf("%d of %d approvers",i,phones.count),Path:strconv.Itoa(i)})}
                    pick,e:=chooseApproval(cmd,"Required phone approvals",choices);if e!=nil{return e}
                    threshold,err=strconv.Atoi(pick);if err!=nil{return err}
                }
            }
            if linux{
                if !validApproval(mode,0){return errors.New("choose remote, local, both or either")}
                for i,p:=range devices{
                    if err=manager.ManageSSH(cmd.Context(),p,"policy",mode);err!=nil{return fmt.Errorf("%d of %d verified; stopped at %s: %w",i,len(devices),p.Name,err)}
                    current,e:=manager.ManagedPolicy(cmd.Context(),p)
                    if e!=nil||mode!=current{return fmt.Errorf("%d of %d verified; check SSH policy for %s",i,len(devices),p.Name)}
                    values[p.ID]=approvalSettings{Mode:current}
                }
            }else{
                if !validApproval(mode,threshold)||mode!="quorum"&&cmd.Flags().Changed("threshold"){return errors.New("choose local, remote, either, both or quorum --threshold 2..16")}
                if mode=="local"&&len(approvers)>0||mode!="quorum"&&len(approvers)>1{return errors.New("invalid number of approvers for this mode")}
                values,err=changeApprovals(cmd.Context(),s,ssh,db,devices,mode,threshold,approvers,input);if err!=nil{return err}
            }
            return printApprovals(cmd,devices,values,jsonOut,linux)
        }}
        sub.Flags().BoolVar(&jsonOut,"json",false,"Print verified settings as JSON (array for multiple devices)")
        if op!="show"{
            modes:="local, remote, either or both"
            if !linux{
                modes="local, remote, either, both or quorum"
                sub.Flags().StringVar(&input,"input","gui","Verify the Mac owner in the system dialog (gui) or a private foreground terminal (tty)")
                sub.Flags().IntVar(&threshold,"threshold",0,"Distinct phone approvals required for quorum (2–16)")
                sub.Flags().StringSliceVar(&approvers,"approvers",nil,"Paired key fingerprints, comma separated (default: primary, or all for quorum)")
            }
            sub.Flags().StringVar(&mode,"mode","",modes)
        }
        parent.AddCommand(sub)
    }
}
