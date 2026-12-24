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
    "strconv"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/approvalplugin"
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
    if err!=nil||json.Unmarshal(out,&result)!=nil{return result,errors.New("cannot verify approval settings; check signed helper and login Keychain")}
    switch result.Error{
    case "":return result,nil
    case "declined":return result,errors.New("local owner verification cancelled or denied; settings unchanged")
    case "unpaired":return result,errors.New("no usable paired phone; check the Mac approval service and janus approval pair")
    case "insufficient":return result,errors.New("not enough distinct paired approvers for this threshold; use janus approval approvers")
    case "invalid":return result,errors.New("invalid approval mode, threshold or approver selection")
    default:return result,errors.New("cannot verify or save the device policy")
    }
}

func approvalTable(ctx context.Context,rows []janus.Profile,namespace string)(map[string]approvalSettings,error){
    ids:=make([]string,0,len(rows))
    for _,p:=range rows{if !p.IsSQLite(){ids=append(ids,p.ID)}}
    if len(ids)==0{return map[string]approvalSettings{},nil}
    result,err:=policyCall(ctx,map[string]any{"op":"show","ids":ids,"namespace":namespace})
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

func configureApproval(parent *cobra.Command,s store.Store,ssh janus.SSHRuntime,db database.Runtime){
    parent.AddCommand(&cobra.Command{Use:"approvers",Short:"List paired phone IPs and public key fingerprints.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        v,err:=policyCall(cmd.Context(),map[string]any{"op":"phones"});if err!=nil{return err}
        if len(v.Phones)==0{fmt.Fprintln(cmd.OutOrStdout(),"No paired approvers.")}
        for _,phone:=range v.Phones{fmt.Fprintln(cmd.OutOrStdout(),phone)}
        return nil
    }})
    for _,op:=range []string{"show","set","policy"}{
        var mode string
        var threshold int
        var jsonOut bool
        var approvers []string
        short:=map[string]string{"show":"Show a saved device's connection approval policy.","set":"Change connection approval (default local). Phone modes require a configured approval address and pairing.","policy":"Show the policy, or set it with --mode."}[op]
        sub:=&cobra.Command{Use:op+" [ID|NAME]",Short:short,Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
            rows,err:=s.List();if err!=nil{return err}
            var p janus.Profile
            if len(args)==1{p,err=resolve(rows,args[0])}else{p,err=pickSavedDevice(cmd,rows,"Select approval device")}
            if err!=nil{return err}
            if p.IsSQLite(){return errors.New("mobile SQLite does not use a saved host credential")}
            changing:=op=="set"||cmd.Flags().Changed("mode")
            if !changing&&(cmd.Flags().Changed("threshold")||len(approvers)>0){return errors.New("use --mode with policy changes")}
            records,err:=approvalTable(cmd.Context(),[]janus.Profile{p},db.Namespace);if err!=nil{return err}
            value:=records[p.ID]
            if changing{
                if !cmd.Flags().Changed("mode"){
                    choices:=[]selector.Candidate{}
                    for _,row:=range [][2]string{{"local","仅本机"},{"remote","仅配对手机"},{"either","本机或手机，先处理生效"},{"both","本机和手机均须批准"},{"quorum","多位独立手机审批人达到门限"}}{
                        label:=row[1];if row[0]==value.Mode{label+=" · 当前"}
                        choices=append(choices,selector.Candidate{Name:label,Path:row[0]})
                    }
                    mode,err=chooseApproval(cmd,p.Name+" · 授权方式",choices);if err!=nil{return err}
                    if mode=="quorum"&&!cmd.Flags().Changed("threshold"){
                        roster,e:=policyCall(cmd.Context(),map[string]any{"op":"phones","mode":mode});if e!=nil{return e}
                        n:=len(roster.Phones);if len(approvers)>0{n=len(approvers)}
                        if n<2{return errors.New("quorum requires at least two independently paired phones")}
                        choices=nil
                        for i:=2;i<=n;i++{choices=append(choices,selector.Candidate{Name:fmt.Sprintf("%d / %d 位审批人",i,n),Path:strconv.Itoa(i)})}
                        pick,e:=chooseApproval(cmd,"选择批准门限",choices);if e!=nil{return e}
                        threshold,err=strconv.Atoi(pick);if err!=nil{return err}
                    }
                }
                if !validApproval(mode,threshold)||mode!="quorum"&&cmd.Flags().Changed("threshold"){return errors.New("choose local, remote, either, both or quorum --threshold 2..16")}
                if mode=="local"&&len(approvers)>0||mode!="quorum"&&len(approvers)>1{return errors.New("invalid number of approvers for this mode")}
                lock:=displayID(p.ID)
                if p.IsNetworkDatabase(){lock=p.Type+"-owner";if p.IsPostgreSQL(){lock+="-"+p.ID}}
                unlock,e:=s.Lock(lock);if e!=nil{return e};defer unlock()
                fresh,e:=s.Get(p.ID);if e!=nil||fresh!=p{return errors.New("device changed; select again")}
                var live bool
                if p.IsNetworkDatabase(){live,e=db.Connected(cmd.Context(),p)}else{live,e=ssh.Connected(cmd.Context(),p)}
                if e!=nil{return e}
                if live{return errors.New("disconnect this device before changing its approval policy")}
                kind:="ssh";if p.IsAgent(){kind="agent"}else if p.IsNetworkDatabase(){kind=p.Type}
                if approvers==nil{approvers=[]string{}}
                reply,e:=policyCall(cmd.Context(),map[string]any{"op":"set","id":p.ID,"name":p.Name,"kind":kind,
                    "binding":p.User+"@"+strings.ToLower(p.Host)+":"+strconv.Itoa(p.Port),"namespace":db.Namespace,
                    "mode":mode,"threshold":threshold,"approvers":approvers})
                if e!=nil{return e}
                value=reply.Policies[p.ID]
                if value.Mode!=mode||value.Threshold!=threshold{return errors.New("policy change not confirmed")}
            }
            if jsonOut{return json.NewEncoder(cmd.OutOrStdout()).Encode(struct{
                ID string `json:"id"`
                Name string `json:"name"`
                approvalSettings
            }{displayID(p.ID),p.Name,value})}
            fmt.Fprintf(cmd.OutOrStdout(),"Device    %s (%s)\nApproval  %s\n",p.Name,displayID(p.ID),approvalLabel(value))
            for _,a:=range value.Approvers{fmt.Fprintln(cmd.OutOrStdout(),"Approver ",a)}
            return nil
        }}
        sub.Flags().BoolVar(&jsonOut,"json",false,"Print verified settings as JSON")
        if op!="show"{
            sub.Flags().StringVar(&mode,"mode","","local, remote, either, both or quorum")
            sub.Flags().IntVar(&threshold,"threshold",0,"Distinct phone approvals required for quorum (2–16)")
            sub.Flags().StringSliceVar(&approvers,"approvers",nil,"Paired key fingerprints, comma separated (default: primary, or all for quorum)")
        }
        parent.AddCommand(sub)
    }
}

func configureLinuxApproval(parent *cobra.Command,s store.Store,manager managedSSH){
    for _,op:=range []string{"show","set","policy"}{
        var mode string
        var asJSON bool
        sub:=&cobra.Command{Use:op+" [ID|NAME]",Short:"View or change SSH connection approval.",Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
            rows,err:=s.List();if err!=nil{return err}
            var devices []janus.Profile
            for _,p:=range rows{if p.DevicePlatform()=="terminal"&&p.DeviceType()=="ssh"{devices=append(devices,p)}}
            var p janus.Profile
            if len(args)==1{p,err=resolve(devices,args[0])}else{p,err=pickSavedDevice(cmd,devices,"Select SSH device")}
            if err!=nil{return err}
            if op=="set"||cmd.Flags().Changed("mode"){
                if mode==""{
                    mode,err=chooseApproval(cmd,"SSH approval",[]selector.Candidate{{Name:"Phone",Path:"remote"},{Name:"Desktop",Path:"local"},{Name:"Both",Path:"both"},{Name:"Either",Path:"either"}})
                    if err!=nil{return err}
                }
                if !validApproval(mode,0){return errors.New("choose remote, local, both or either")}
                if err=manager.ManageSSH(cmd.Context(),p,"policy",mode);err!=nil{return err}
            }
            current,err:=manager.ManagedPolicy(cmd.Context(),p);if err!=nil{return err}
            if current==""||mode!=""&&mode!=current{return errors.New("SSH policy not confirmed")}
            if asJSON{return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"id":displayID(p.ID),"name":p.Name,"mode":current})}
            fmt.Fprintf(cmd.OutOrStdout(),"Device    %s (%s)\nApproval  %s\n",p.Name,displayID(p.ID),current)
            return nil
        }}
        sub.Flags().BoolVar(&asJSON,"json",false,"Print verified settings as JSON")
        if op!="show"{sub.Flags().StringVar(&mode,"mode","","remote, local, both or either")}
        parent.AddCommand(sub)
    }
}
