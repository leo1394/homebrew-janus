package cli

import (
    "errors"
    "fmt"
    "io"
    "strings"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/store"
)

type approverInfo struct{
    Fingerprint string
    Endpoint string
    Primary bool
}

func approversCommand(s store.Store)*cobra.Command{
    run:=func(cmd *cobra.Command,args []string)error{
        v,err:=policyCall(cmd.Context(),map[string]any{"op":"phones"});if err!=nil{return err}
        if len(v.PhoneDetails)==0&&len(v.Phones)>0{
            // A legacy helper provides display strings only. Never attach a
            // persistent label to a shortened or parsed fingerprint.
            if len(args)>0{return errors.New("update Janus and its signed helper before labeling phones")}
            for _,phone:=range v.Phones{fmt.Fprintln(cmd.OutOrStdout(),phone)}
            return nil
        }
        return renderApprovers(cmd.OutOrStdout(),s,v.PhoneDetails,args)
    }
    cmd:=&cobra.Command{Use:"approvers",Short:"List paired phones, local labels, endpoints and signing key fingerprints.",Args:cobra.NoArgs,RunE:run}
    cmd.AddCommand(&cobra.Command{Use:"label FINGERPRINT NAME",Short:"Set a display name on this Mac without changing pairing or permissions.",Args:cobra.ExactArgs(2),RunE:run})
    cmd.AddCommand(&cobra.Command{Use:"clear-label FINGERPRINT",Short:"Remove a local display name without unpairing the phone.",Args:cobra.ExactArgs(1),RunE:run})
    return cmd
}

func renderApprovers(out io.Writer,s store.Store,phones []approverInfo,args []string)error{
    if len(args)>0{
        prefix:=strings.ToLower(args[0])
        if len(prefix)<16{return errors.New("use at least 16 characters of the paired phone fingerprint")}
        var id string
        for _,phone:=range phones{
            if !strings.HasPrefix(phone.Fingerprint,prefix){continue}
            if id!=""{return errors.New("ambiguous fingerprint; specify the complete fingerprint")}
            id=phone.Fingerprint
        }
        if id==""{return errors.New("unknown fingerprint; check janus approval approvers")}
        name:=""
        if len(args)==2{
            name=strings.TrimSpace(args[1])
            if name==""{return errors.New("provide a phone label or use clear-label")}
        }
        if err:=s.SetApproverLabel(id,name);err!=nil{return err}
    }
    if len(phones)==0{_,err:=fmt.Fprintln(out,"No paired approvers.");return err}
    rows:=[][]string{{"ROLE","ENDPOINT","FINGERPRINT","LABEL"}}
    for _,phone:=range phones{
        name,err:=s.ApproverLabel(phone.Fingerprint)
        if err!=nil{return err}
        if name==""{name="—"}
        role:="Secondary";if phone.Primary{role="Primary"}
        short:=phone.Fingerprint[:16]
        for _,other:=range phones{
            if other.Fingerprint!=phone.Fingerprint&&strings.HasPrefix(other.Fingerprint,short){short=phone.Fingerprint;break}
        }
        rows=append(rows,[]string{role,phone.Endpoint,short,name})
    }
    _,err:=io.WriteString(out,displayTable(rows));return err
}
