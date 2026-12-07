package cli

import (
    "fmt"
    "io"
)

// Ctrl-] reserves a small local command namespace only on multiplex servers.
// Ctrl-] t is explicit takeover intent; ordinary viewer input is discarded.
type agentControlKeys struct{prefix bool;sequence []byte}
func(k *agentControlKeys)feed(data []byte,control bool)([]byte,[]string){
    var output []byte;var actions []string
    for _,b:=range data{
        if len(k.sequence)>0{
            k.sequence=append(k.sequence,b)
            if len(k.sequence)==2&&(b=='['||b=='P'||b==']'){continue}
            stringReport:=len(k.sequence)>1&&(k.sequence[1]=='P'||k.sequence[1]==']')
            if stringReport&&b!=7&&!(b=='\\'&&len(k.sequence)>2&&k.sequence[len(k.sequence)-2]==27)&&len(k.sequence)<256{continue}
            if !stringReport&&k.sequence[1]=='['&&(b<0x40||b>0x7e)&&len(k.sequence)<256{continue}
            sequence:=string(k.sequence);k.sequence=nil
            switch sequence{
            case "\x1b[93;5u","\x1b[93;5:1u","\x1b[27;5;93~":b=29
            case "\x1b[113u","\x1b[113;1u":if k.prefix{b='q'}else{if control{output=append(output,sequence...)};continue}
            default:if control&&!k.prefix{output=append(output,sequence...)};continue
            }
        }else if b==27{k.sequence=[]byte{b};continue}
        if k.prefix{switch b{case 't':k.prefix=false;actions=append(actions,"takeover");case 'r':k.prefix=false;actions=append(actions,"release");case 'q':k.prefix=false;return nil,append(actions,"detach");case 29:k.prefix=false;if control{output=append(output,b)}};continue}
        if b==29{k.prefix=true;continue};if control{output=append(output,b)}
    }
    if len(actions)>0{output=nil}
    return output,actions
}

func(k *agentControlKeys)flush(control bool)[]byte{
    pending:=k.sequence;k.sequence=nil
    if control&&!k.prefix{return pending};return nil
}
func writeAgentControlNotice(out io.Writer,role string){fmt.Fprintf(out,"\x1b]2;Janus %s | Ctrl-] then q: detach, t: take, r: release\a",role)}
