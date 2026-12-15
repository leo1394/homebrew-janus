package cli

import (
    "errors"
    "fmt"
    "os"
    "strconv"
    "sort"
    "strings"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func runDeviceBatch(cmd *cobra.Command,s store.Store,args []string,operation func(janus.Profile)error)error{
    rows,err:=savedDevices(s);if err!=nil{return err}
    return runTargetBatch(cmd,rows,args,operation)
}
func runTargetBatch(cmd *cobra.Command,rows []janus.Profile,args []string,operation func(janus.Profile)error)error{
    removing:=cmd.Name()=="remove"
    if len(args)==0{
        if len(rows)==0{if removing{return errors.New("no saved devices or accounts to remove")};return errors.New("no SSH devices; run 'janus spawn user@host'")}
        candidates:=make([]selector.Candidate,0,len(rows))
        for _,p:=range rows{kind:=p.DeviceType();if removing{if p.Platform=="credential"{kind+=" account"}else{kind+=" device"}};detail:=kind+" · "+store.Target(p);if p.IsSQLite(){detail=kind+" · local registration"};if p.Platform=="android"||p.Platform=="ios"{detail=p.Platform+" · "+p.Type+" · Janus history only"};candidates=append(candidates,selector.Candidate{Name:p.Name,Path:displayID(p.ID),Detail:detail})}
        title:="Select devices to "+cmd.Name();if removing{title="Select devices and accounts to remove"}
        chosen,ok,err:=selector.SelectMany(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:title,EmptySelectionNotice:"Select at least one device before confirming."},candidates)
        if err!=nil{return fmt.Errorf("device selector: %w; specify IDs or names when non-interactive",err)}
        if !ok{return errors.New("device selection cancelled")}
        for _,candidate:=range chosen{args=append(args,candidate.Path)}
    }
    style:=terminal.New(cmd.ErrOrStderr())
    succeeded,failed,unmatched,skipped:=0,0,0,0
    seen:=map[string]bool{}
    selected:=[]janus.Profile{}
    for _,arg:=range args{
        p,err:=resolveBatchTarget(rows,arg)
        if err!=nil{unmatched++;fmt.Fprintf(cmd.ErrOrStderr(),"%s %q: %v\n",style.Warning("Unmatched:"),arg,err);continue}
        if seen[p.ID]{skipped++;continue};seen[p.ID]=true
        selected=append(selected,p)
    }
    // Stable ordering applies after selection/resolution/deduplication, so both
    // the picker and explicit arguments remove devices before accounts.
    if removing{sort.SliceStable(selected,func(i,j int)bool{return selected[i].Platform!="credential"&&selected[j].Platform=="credential"})}
    for _,p:=range selected{
        if err:=operation(p);err!=nil{
            failed++
            var referenced *store.AccountReferencedError
            if errors.As(err,&referenced){
                fmt.Fprintln(cmd.ErrOrStderr(),style.Failure(fmt.Sprintf("Removal failed: the selected %s account is still referenced by devices.",referenced.Kind)))
                fmt.Fprintln(cmd.ErrOrStderr())
                fmt.Fprintln(cmd.ErrOrStderr(),style.Warning("Devices referencing this account:"))
                for _,device:=range referenced.Devices{fmt.Fprintf(cmd.ErrOrStderr(),"  %s • %s\n",style.Identifier(device.ID),device.Name)}
                fmt.Fprintln(cmd.ErrOrStderr(),"\n"+style.Warning("To remove this account, first remove the device records listed above."))
                fmt.Fprint(cmd.ErrOrStderr(),"Alternatively, select these devices and the account in the same batch;\ndevices will be removed before accounts.\n\n")
            }else{d:=diagnoseFailure(cmd.CommandPath(),err);if d.canceled{d.title="Failed: "+diagnosticText(p.Name)+": "+strings.Join(strings.Fields(diagnosticText(err.Error()))," ")}else{d.title="Failed: "+diagnosticText(p.Name)+" — "+d.title};renderFailure(cmd.ErrOrStderr(),d);fmt.Fprintln(cmd.ErrOrStderr())}
            continue
        }
        succeeded++;fmt.Fprintf(cmd.OutOrStdout(),"%s: %s — done\n",cmd.Name(),p.Name)
    }
    color:=false;if f,ok:=cmd.OutOrStdout().(*os.File);ok{_,noColor:=os.LookupEnv("NO_COLOR");color=term.IsTerminal(int(f.Fd()))&&!noColor&&os.Getenv("TERM")!="dumb"}
    fmt.Fprintf(cmd.OutOrStdout(),"Total: %s  Succeeded: %s  Failed: %s",
        batchNumber(len(args),"36",color),batchNumber(succeeded,"32",color),batchNumber(failed,"31",color))
    if unmatched>0{fmt.Fprintf(cmd.OutOrStdout(),"  Unmatched: %s",batchNumber(unmatched,"33",color))}
    if skipped>0{fmt.Fprintf(cmd.OutOrStdout(),"  Duplicates skipped: %s",batchNumber(skipped,"33",color))}
    fmt.Fprintln(cmd.OutOrStdout())
    if failed+unmatched>0{if removing{return &reportedBatchError{"batch completed with unsuccessful devices or accounts"}};return &reportedBatchError{"batch completed with unsuccessful devices"}}
    return nil
}
func batchNumber(n int,code string,color bool)string{
    text:=strconv.Itoa(n);if color{return "\x1b[1;"+code+"m"+text+"\x1b[0m"};return text
}

func resolveBatchTarget(rows []janus.Profile,arg string)(janus.Profile,error){
    for _,p:=range rows{if strings.EqualFold(p.ID,arg)||strings.EqualFold(displayID(p.ID),arg)||p.Platform=="credential"&&p.ID==store.CanonicalAccountID(arg){return p,nil}}
    matches:=[]janus.Profile{};for _,p:=range rows{if strings.EqualFold(p.Name,arg){matches=append(matches,p)}}
    if len(matches)==1{return matches[0],nil};if len(matches)>1{return janus.Profile{},fmt.Errorf("ambiguous name %q; use a full ID",arg)}
    return janus.Profile{},fmt.Errorf("unknown target %q",arg)
}

// The batch has already printed actionable errors and its final summary.
// Keep a nonzero exit status without appending generic errors/help afterwards.
type reportedBatchError struct{message string}
func(e *reportedBatchError)Error()string{return e.message}
func ErrorAlreadyReported(err error)bool{var reported *reportedBatchError;return errors.As(err,&reported)}
