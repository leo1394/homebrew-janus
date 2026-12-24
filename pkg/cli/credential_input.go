package cli

import (
    "errors"
    "strings"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/credentialinput"
)

const inputHelp="New password input: auto, gui or tty (private terminal, no echo). Does not change approvals."

func setCredentialInput(cmd *cobra.Command,value string)error{
    if value!="auto"&&value!="gui"&&value!="tty"{return errors.New("--input must be auto, gui or tty")}
    mode:=credentialinput.Resolve(value)
    if value=="tty"&&mode==credentialinput.Unavailable{return credentialinput.ErrUnavailable}
    cmd.SetContext(credentialinput.WithMode(cmd.Context(),mode))
    return nil
}

func withCredentialInput(cmd *cobra.Command)*cobra.Command{
    var input string
    help:=inputHelp
    if cmd.Name()=="connect"{help="Input mode: auto, gui or tty. In a private terminal, Agent MFA digits are visible and passwords are hidden. Does not change approvals."}
    cmd.Flags().StringVar(&input,"input","auto",help)
    cmd.RegisterFlagCompletionFunc("input",func(*cobra.Command,[]string,string)([]string,cobra.ShellCompDirective){
        return []string{"auto","gui","tty"},cobra.ShellCompDirectiveNoFileComp
    })
    cmd.PreRunE=func(cmd *cobra.Command,args []string)error{return setCredentialInput(cmd,input)}
    return cmd
}

// spawn passes SSH options and the remote command through verbatim. Consume
// only Janus flags before the command, never an option value or remote argv.
func spawnInput(args []string)([]string,string,error){
    out:=make([]string,0,len(args))
    value,seen,target,db:="auto",false,false,false
    for i:=0;i<len(args);i++{
        a:=args[i]
        if a=="--"{out=append(out,args[i:]...);break}
        if a=="--input"||strings.HasPrefix(a,"--input="){
            if seen{return nil,"",errors.New("specify --input only once")}
            seen=true
            if a=="--input"{
                i++;if i==len(args){return nil,"",errors.New("--input requires auto, gui or tty")}
                value=args[i]
            }else{value=strings.TrimPrefix(a,"--input=")}
            continue
        }
        if len(out)==0{
            db=a=="mysql"||postgresAlias(a)
            if a=="agent"||a=="sqlite"{out=append(out,args[i:]...);break}
        }
        if target&&!db&&a!="-p"{out=append(out,args[i:]...);break}
        out=append(out,a)
        parameter:=a=="-p"
        if db{
            parameter=parameter||a=="--port"||a=="-d"||a=="--database"||a=="--ca"||a=="--tls"
        }else if !strings.HasPrefix(a,"-")||a=="-"{
            target=true
        }else if a!="--local-ssh"{
            for j:=1;j<len(a);j++{
                if strings.ContainsRune("BbcDEeFIiJLlmOoPpQRSWw",rune(a[j])){parameter=j==len(a)-1;break}
            }
        }
        if parameter&&i+1<len(args){i++;out=append(out,args[i])}
    }
    return out,value,nil
}
