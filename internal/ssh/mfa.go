package ssh

import (
    "context"
    "errors"
    "os"
    "os/exec"
    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "time"
)
func (r *Runtime) AgentMFA(ctx context.Context,target janus.AgentMFATarget)([]byte,error){
    if target.Type!=""&&!janus.ValidAgentType(target.Type){return nil,errors.New("invalid MFA agent type")}
    if target.InstanceName!=""{if err:=ValidateAgentInstance(target.InstanceName);err!=nil{return nil,err}}
    helper,err:=r.helper();if err!=nil{return nil,err}
    bounded,cancel:=context.WithTimeout(ctx,3*time.Minute+5*time.Second);defer cancel()
    tty:=credentialinput.Mode(ctx)==credentialinput.TTY
    action:="--agenux-mfa";if tty{action="--agenux-mfa-tty"}
    command:=exec.CommandContext(bounded,helper,action)
    if tty{
        // Give the helper time to restore terminal echo on cancellation.
        command.Cancel=func()error{return command.Process.Signal(os.Interrupt)}
        command.WaitDelay=2*time.Second
    }
    command.Env=append(os.Environ(),"JANUS_MFA_TARGET="+target.Target,"JANUS_MFA_TYPE="+target.Type,"JANUS_MFA_INSTANCE="+target.InstanceName)
    // Never include native stdout/stderr (which could contain a code) in errors.
    code,err:=command.Output()
    if err!=nil{
        clear(code)
        if tty{
            var exit *exec.ExitError
            if errors.As(err,&exit){
                switch exit.ExitCode(){
                case 2:return nil,errors.New("MFA entry cancelled")
                case 3:return nil,errors.New("invalid MFA entry")
                case 4:return nil,errors.New("MFA entry timed out")
                }
            }
            return nil,errors.New("MFA terminal unavailable")
        }
        return nil,errors.New("MFA entry cancelled or unavailable")
    }
    if len(code)!=6{clear(code);return nil,errors.New("invalid MFA entry")}
    for _,digit:=range code{if digit<'0'||digit>'9'{clear(code);return nil,errors.New("invalid MFA entry")}}
    return code,nil
}
