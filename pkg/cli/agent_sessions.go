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
    root:=&cobra.Command{Use:"session",Short:"Inspect, import or attach explicitly offered agent sessions."}
    for _,operation:=range []string{"discover","import","external-list","external-attach","stop"}{
        operation:=operation;use:=operation+" DEVICE";n:=1;if operation=="stop"{use+=" SESSION_ID";n=2}
        argsRule:=cobra.ExactArgs(n)
        if operation=="import"{use+=" [CANDIDATE_ID]";argsRule=cobra.RangeArgs(1,2)}
        if operation=="external-attach"{use+=" [TARGET_ID]";argsRule=cobra.RangeArgs(1,2)}
        command:=&cobra.Command{Use:use,Args:argsRule,Short:"Manage server-scoped sessions with native authentication.",RunE:func(cmd *cobra.Command,args []string)error{
            rows,err:=s.List();if err!=nil{return err};p,err:=resolve(rows,args[0]);if err!=nil{return err};if !p.IsAgent(){return errors.New("A2X device required")}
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
            case "stop":err=call("session.stop",map[string]string{"sessionId":args[1]},&result)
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
        }}
        root.AddCommand(command)
    };return root
}
