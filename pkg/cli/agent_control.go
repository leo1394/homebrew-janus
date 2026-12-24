package cli

import (
    "fmt"
    "io"
    "strings"
)

// Only Ctrl-] m is local on legacy servers. Multiplex servers also reserve
// takeover, release and detach. Never interpret pasted bytes as local actions.
type agentControlKeys struct{
    prefix,legacy bool
    legacyPrefix string
    sequence []byte
    paste,discardPaste bool
    startMatch,endMatch int
    staleStart bool
}
const pasteStart="\x1b[200~"
const pasteEnd="\x1b[201~"

func(k *agentControlKeys)changeEpoch(){
    k.prefix=false
    if k.paste{k.discardPaste=true}
    if len(k.sequence)>0&&strings.HasPrefix(pasteStart,string(k.sequence)){k.startMatch=len(k.sequence)}
    if k.startMatch>0{k.staleStart=true}
    k.sequence=nil
}
func(k *agentControlKeys)feed(data []byte,control bool)([]byte,[]string){
    var output []byte;var actions []string
    for _,b:=range data{
        // An incomplete opener may already have been flushed as a standalone
        // Escape, or discarded on a control change. Still recognize its tail.
        if k.startMatch>0{
            if b==pasteStart[k.startMatch]{
                if control&&!k.staleStart{output=append(output,b)}
                k.startMatch++
                if k.startMatch==len(pasteStart){
                    k.paste=true;k.discardPaste=k.staleStart||!control;k.startMatch=0;k.staleStart=false
                }
                continue
            }
            k.startMatch=0;k.staleStart=false
        }
        if k.paste{
            if !control{k.discardPaste=true}
            if !k.discardPaste{output=append(output,b)}
            if b==pasteEnd[k.endMatch]{k.endMatch++}else if b==27{k.endMatch=1}else{k.endMatch=0}
            if k.endMatch==len(pasteEnd){k.paste=false;k.endMatch=0}
            continue
        }
        var sequence string
        if len(k.sequence)>0{
            k.sequence=append(k.sequence,b)
            if len(k.sequence)==2&&(b=='['||b=='P'||b==']'){continue}
            stringReport:=len(k.sequence)>1&&(k.sequence[1]=='P'||k.sequence[1]==']')
            if stringReport&&b!=7&&!(b=='\\'&&len(k.sequence)>2&&k.sequence[len(k.sequence)-2]==27)&&len(k.sequence)<256{continue}
            if !stringReport&&k.sequence[1]=='['&&(b<0x40||b>0x7e)&&len(k.sequence)<256{continue}
            sequence=string(k.sequence);k.sequence=nil
            switch sequence{
            case pasteStart:
                k.paste=true;k.discardPaste=!control||k.prefix
                if !k.discardPaste{output=append(output,sequence...)}
                continue
            case "\x1b[93;5u","\x1b[93;5:1u","\x1b[27;5;93~":b=29
            case "\x1b[113u","\x1b[113;1u":b='q'
            case "\x1b[109u","\x1b[109;1u":b='m'
            default:b=0
            }
        }else if b==27{k.sequence=[]byte{b};continue}
        if k.prefix&&b=='m'{k.prefix=false;k.legacyPrefix="";actions=append(actions,"mouse");continue}
        if k.legacy&&k.prefix{
            output=append(output,k.legacyPrefix...);k.prefix=false;k.legacyPrefix=""
        }
        if k.prefix{switch b{case 't':k.prefix=false;actions=append(actions,"takeover");case 'r':k.prefix=false;actions=append(actions,"release");case 'q':k.prefix=false;return nil,append(actions,"detach");case 29:k.prefix=false;if control{output=append(output,b)}};continue}
        if b==29{
            k.prefix=true
            if k.legacy{k.legacyPrefix=sequence;if sequence==""{k.legacyPrefix="\x1d"}}
            continue
        }
        if control{if sequence!=""{output=append(output,sequence...)}else{output=append(output,b)}}
    }
    for _,action:=range actions{if action!="mouse"{output=nil;break}}
    return output,actions
}

func(k *agentControlKeys)flush(control bool)[]byte{
    pending:=k.sequence;k.sequence=nil
    if len(pending)>0&&strings.HasPrefix(pasteStart,string(pending)){
        k.startMatch=len(pending);k.staleStart=!control||k.prefix
    }
    if k.legacy&&k.prefix{
        pending=append([]byte(k.legacyPrefix),pending...);k.prefix=false;k.legacyPrefix=""
    }
    if control&&!k.prefix{return pending};return nil
}
func writeAgentControlNotice(out io.Writer,role string){fmt.Fprintf(out,"\x1b]2;Janus %s | Ctrl-] then q: detach, t: take, r: release, m: mouse\a",role)}
