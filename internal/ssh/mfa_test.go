package ssh

import (
    "context"
    "os"
    "path/filepath"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestAgentMFAInput(t *testing.T){
    target:=janus.AgentMFATarget{Target:"test@example.test:22",Type:"codex",InstanceName:"test"}
    for _,tc:=range []struct{name,mode,action,output,want,failure string}{
        {"terminal",credentialinput.TTY,"--agenux-mfa-tty","printf 012345","012345",""},
        {"desktop",credentialinput.GUI,"--agenux-mfa","printf 123456","123456",""},
        {"short",credentialinput.TTY,"--agenux-mfa-tty","printf 12345","","invalid MFA entry"},
        {"extra",credentialinput.TTY,"--agenux-mfa-tty","echo 012345","","invalid MFA entry"},
        {"letters",credentialinput.TTY,"--agenux-mfa-tty","printf 12test","","invalid MFA entry"},
        {"cancelled",credentialinput.TTY,"--agenux-mfa-tty","printf 012345; echo private >&2; exit 2","","MFA entry cancelled"},
        {"invalid",credentialinput.TTY,"--agenux-mfa-tty","exit 3","","invalid MFA entry"},
        {"timeout",credentialinput.TTY,"--agenux-mfa-tty","exit 4","","MFA entry timed out"},
        {"unavailable",credentialinput.TTY,"--agenux-mfa-tty","exit 1","","MFA terminal unavailable"},
    }{
        t.Run(tc.name,func(t *testing.T){
            r:=&Runtime{Helper:filepath.Join(t.TempDir(),"helper")}
            script:="#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = "+tc.action+" ] || exit 9\n"+tc.output+"\n"
            if err:=os.WriteFile(r.Helper,[]byte(script),0700);err!=nil{t.Fatal(err)}
            code,err:=r.AgentMFA(credentialinput.WithMode(context.Background(),tc.mode),target)
            if tc.failure!=""{
                if err==nil||err.Error()!=tc.failure||code!=nil{t.Fatal("unexpected MFA failure response")}
            }else if err!=nil||string(code)!=tc.want{t.Fatal("unexpected MFA response")}
        })
    }
}
