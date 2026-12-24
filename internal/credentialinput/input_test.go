package credentialinput

import (
    "context"
    "testing"
)

func TestSelection(t *testing.T){
    for _,tc:=range []struct{request,key string;desktop,terminal bool;want string}{
        {"auto","",true,true,GUI},{"auto","",false,true,TTY},
        {"auto","SSH_CONNECTION",true,true,TTY},{"auto","SSH_TTY",true,false,Unavailable},
        {"auto","SSH_CLIENT",true,true,TTY},{"auto","",false,false,Unavailable},
        {"tty","",true,true,TTY},{"tty","",true,false,Unavailable},
        {"gui","SSH_CONNECTION",true,true,GUI},{"tty","CI",true,true,Unavailable},
        {"tty","CODEX_THREAD_ID",false,true,Unavailable},{"auto","CLAUDECODE",false,true,Unavailable},
        {"auto","CI",true,true,Unavailable},{"tty","JANUS_NONINTERACTIVE",false,true,Unavailable},
        {"tty","OPENCODE",true,true,Unavailable},{"stdin","",false,true,Unavailable},
    }{
        got:=resolve(tc.request,tc.desktop,tc.terminal,func(k string)string{if k==tc.key{return "1"};return ""})
        if got!=tc.want{t.Fatalf("%+v got %s",tc,got)}
    }
    original:=WithMode(context.Background(),GUI)
    if Mode(WithMode(original,TTY))!=TTY||Mode(original)!=GUI{t.Fatal("mode escaped its invocation")}
}
