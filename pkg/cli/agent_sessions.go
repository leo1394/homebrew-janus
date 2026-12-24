package cli

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/a2x"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
)

type importCandidate struct{CandidateID,Type,SourceID,State,Reason string;Importable bool}
type externalTarget struct{TargetID,Type,Mode string}

func manageAgentSessions(cmd *cobra.Command,p janus.Profile,operation string,supported func(string)bool,call func(string,any,any)error)error{
    if operation!="session"&&!supported("session."+operation){return fmt.Errorf("server does not advertise session.%s",operation)}
    actions:=[]selector.Action{{Key:'l',Label:"list"}}
    if operation!="delete"&&supported("session.stop"){actions=append(actions,selector.Action{Key:'s',Label:"stop",Confirm:true})}
    if operation!="stop"&&supported("session.delete"){actions=append(actions,selector.Action{Key:'d',Label:"delete",Confirm:true})}
    in,_:=cmd.InOrStdin().(*os.File)
    title:="Agent sessions — "+p.Name
    summary:=""
    failures:=map[string]string{}
    checked:=map[string]bool{}
    for{
        var listing struct{Sessions []a2x.Session}
        if err:=call("session.list",struct{}{},&listing);err!=nil{return err}
        if err:=validateAgentSessions(listing.Sessions);err!=nil{return err}
        if len(listing.Sessions)==0{
            fmt.Fprintf(cmd.ErrOrStderr(),"No sessions on %s.\n",p.Name)
            return nil
        }
        rows:=make([]selector.Candidate,0,len(listing.Sessions))
        for _,session:=range listing.Sessions{
            state:=strings.Join(strings.Fields(diagnosticText(session.ProcessState))," ")
            if state==""{state="unknown"}
            if session.IsTerminalAttached(){state+=" · attached"}
            if session.Exclusive{state+=" · exclusive"}
            detail:=diagnosticText(agentSessionTitle(session))
            if reason:=failures[session.ID];reason!=""{detail=reason+" · "+detail}
            rows=append(rows,selector.Candidate{Name:state,Path:session.ID,Detail:detail,Checked:checked[session.ID]})
        }
        prompt:=selector.Prompt{Title:title+summary,EmptySelectionNotice:"Select one or more sessions first."}
        selected,key,err:=selector.SelectAction(cmd.Context(),in,cmd.ErrOrStderr(),prompt,rows,actions)
        if err!=nil{return fmt.Errorf("session selector: %w; use janus agent session list DEVICE for JSON",err)}
        if key==0{return nil}
        summary=""
        failures=map[string]string{}
        clear(checked)
        if key=='l'{
            for _,row:=range selected{checked[row.Path]=true}
            continue
        }
        action:=""
        switch key{
        case 's':action="stop"
        case 'd':action="delete"
        default:return errors.New("unknown session action")
        }
        for _,row:=range selected{
            err:=call("session."+action,map[string]string{"sessionId":row.Path},nil)
            if err==nil{
                fmt.Fprintf(cmd.OutOrStdout(),"%s: %s — done\n",action,row.Path)
                continue
            }
            reason,rejected:=a2x.SessionRejection(err)
            if !rejected{return fmt.Errorf("%s %s: outcome unknown; refresh the session list: %w",action,row.Path,err)}
            if action=="delete"&&reason=="Session busy"{reason="Busy — stop first"}
            failures[row.Path]=reason
            fmt.Fprintf(cmd.ErrOrStderr(),"%s: %s — %s\n",action,row.Path,reason)
        }
        summary=fmt.Sprintf(" · %s: %d succeeded, %d failed",action,len(selected)-len(failures),len(failures))
    }
}
func importRows(candidates []importCandidate)([]selector.Candidate,error){
    if len(candidates)>1000{return nil,errors.New("too many history candidates")}
    rows:=[]selector.Candidate{};seen:=map[string]bool{}
    for _,c:=range candidates{
        if c.CandidateID==""||len(c.CandidateID)>1024||safeAgentText(c.CandidateID)!=c.CandidateID||strings.ContainsAny(c.CandidateID,"\n\t")||seen[c.CandidateID]{return nil,errors.New("invalid candidate identity")};seen[c.CandidateID]=true
        disabled:=!c.Importable||c.State!="snapshot"
        rows=append(rows,selector.Candidate{Name:safeAgentText(c.Type+" · "+c.SourceID),Path:c.CandidateID,Detail:safeAgentText(c.State+" · "+c.Reason),Disabled:disabled,DisabledReason:"This history cannot be imported: "+safeAgentText(c.Reason)})
    };return rows,nil
}
func agentSessionCommand(s store.Store,r janus.SSHRuntime)*cobra.Command{
    root:=&cobra.Command{Use:"session [DEVICE]",Args:cobra.MaximumNArgs(1),Short:"Manage agent sessions interactively.",
        Long:"Select an agent when DEVICE is omitted. Use Space to select sessions, A to toggle all, s to stop, d to delete, l to refresh the list and q to quit. Stop running sessions before deleting them.",
        Example:"  janus agent session\n  janus agent session my-agent\n  janus agent session list my-agent"}
    run:=func(cmd *cobra.Command,args []string)error{
            operation:=cmd.Name()
            rows,err:=s.List();if err!=nil{return err}
            var p janus.Profile
            if len(args)==0{
                agents:=[]janus.Profile{}
                for _,row:=range rows{if row.IsAgent(){agents=append(agents,row)}}
                if len(agents)==0&&operation=="session"{
                    fmt.Fprintln(cmd.ErrOrStderr(),"No saved agents. Use janus spawn agent to register one.")
                    return cmd.Help()
                }
                p,err=pickSavedDevice(cmd,agents,"Select agent device")
            }else{
                p,err=resolve(rows,args[0])
                if err!=nil&&operation=="session"&&len(cmd.SuggestionsFor(args[0]))>0{return unknownSubcommand(cmd,args[0])}
            }
            if err!=nil{return err};if !p.IsAgent(){return errors.New("A2X device required")}
            transport,ok:=r.(agentTransport);if !ok{return errors.New("runtime does not support Agenux")}
            stream,err:=transport.Agenux(cmd.Context(),p);if err!=nil{return err};defer stream.Close()
            client,err:=a2x.New(stream,nil,nil);if err!=nil{return err};defer client.Close()
            _,info,legacy,err:=verifyConnectedAgent(cmd.Context(),s,r,p,client,false,"");if err!=nil{return err};if legacy{return errors.New("verified agent identity required")}
            supported:=func(method string)bool{for _,m:=range info.Methods{if m==method{return true}};return false}
            call:=func(method string,params any,result any)error{if !supported(method){return fmt.Errorf("server does not advertise %s",method)};ctx,stop:=context.WithTimeout(cmd.Context(),30*time.Second);defer stop();return client.Call(ctx,method,params,result)}
            var result json.RawMessage
            switch operation{
            case "discover":err=call("session.discover",struct{}{},&result)
            case "external-list":err=call("session.external.list",struct{}{},&result)
            case "list":err=call("session.list",struct{}{},&result)
            case "history":return printSessionHistory(cmd.OutOrStdout(),args[1],call)
            case "rename":err=call("session.rename",map[string]string{"sessionId":args[1],"name":args[2]},&result)
            case "session","stop","delete":
                if len(args)<2{return manageAgentSessions(cmd,p,operation,supported,call)}
                err=call("session."+operation,map[string]string{"sessionId":args[1]},&result)
            case "import","external-attach":
                candidates:=[]selector.Candidate{};method:="session.import";field:="candidateId"
                if len(args)==2{
                    if operation=="external-attach"{method="session.external.attach";field="targetId"}
                    if args[1]==""||len(args[1])>1024||safeAgentText(args[1])!=args[1]||strings.ContainsAny(args[1],"\n\t"){return errors.New("invalid session source ID")}
                    err=call(method,map[string]string{field:args[1]},&result);break
                }
                if operation=="import"{
                    var listing struct{Candidates []importCandidate};if err=call("session.discover",struct{}{},&listing);err!=nil{return err}
                    candidates,err=importRows(listing.Candidates);if err!=nil{return err}
                }else{
                    method="session.external.attach";field="targetId";var listing struct{Targets []externalTarget}
                    if err=call("session.external.list",struct{}{},&listing);err!=nil{return err}
                    if len(listing.Targets)>1000{return errors.New("too many external targets")}
                    seen:=map[string]bool{};for _,target:=range listing.Targets{
                        if target.TargetID==""||len(target.TargetID)>1024||safeAgentText(target.TargetID)!=target.TargetID||strings.ContainsAny(target.TargetID,"\n\t")||seen[target.TargetID]{return errors.New("invalid external target")};seen[target.TargetID]=true
                        candidates=append(candidates,selector.Candidate{Name:safeAgentText(target.Type),Path:target.TargetID,Detail:safeAgentText(target.Mode),Disabled:target.Mode!="service",DisabledReason:"This external process does not offer a supported attachment interface."})
                    }
                }
                if !supported(method){return fmt.Errorf("server does not advertise %s",method)}
                if len(candidates)==0{return errors.New("no eligible server-scoped candidates")}
                chosen,ok,err:=selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select agent session source"},candidates);if err!=nil{return err};if !ok{return errors.New("session operation canceled")}
                allowed:=false;for _,candidate:=range candidates{if candidate.Path==chosen.Path&&!candidate.Disabled{allowed=true}};if !allowed{return errors.New("unavailable session source")}
                // Interactive discovery and import share one MFA; the server also accepts scoped, unexpired IDs across authenticated connections.
                err=call(method,map[string]string{field:chosen.Path},&result)
            }
            if err!=nil{return err};return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
    }
    root.RunE=run
    root.AddCommand(
        &cobra.Command{Use:"history DEVICE SESSION_ID",Args:cobra.ExactArgs(2),Short:"Print available conversation history.",RunE:run},
        &cobra.Command{Use:"rename DEVICE SESSION_ID TITLE",Args:cobra.ExactArgs(3),Short:"Set a session title.",RunE:run},
        &cobra.Command{Use:"list [DEVICE]",Args:cobra.MaximumNArgs(1),Short:"List agent sessions as JSON.",RunE:run},
        &cobra.Command{Use:"stop [DEVICE [SESSION_ID]]",Args:cobra.MaximumNArgs(2),Short:"Stop an agent session or select sessions to stop.",RunE:run},
        &cobra.Command{Use:"delete [DEVICE [SESSION_ID]]",Args:cobra.MaximumNArgs(2),Short:"Delete a stopped session or select sessions to delete.",RunE:run},
        &cobra.Command{Use:"discover DEVICE",Args:cobra.ExactArgs(1),Short:"Discover importable sessions.",RunE:run},
        &cobra.Command{Use:"import DEVICE [CANDIDATE_ID]",Args:cobra.RangeArgs(1,2),Short:"Import a session snapshot.",RunE:run},
        &cobra.Command{Use:"external-list DEVICE",Args:cobra.ExactArgs(1),Short:"List available external sessions.",RunE:run},
        &cobra.Command{Use:"external-attach DEVICE [TARGET_ID]",Args:cobra.RangeArgs(1,2),Short:"Attach an external session.",RunE:run},
    )
    return root
}
