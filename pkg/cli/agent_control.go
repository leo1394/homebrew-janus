package cli

import (
    "fmt"
    "io"
    "strings"
)

// Only Ctrl-] m is local on legacy servers. Multiplex servers also reserve
// takeover, release and detach. Never interpret pasted bytes as local actions.
type agentControlKeys struct{
    viewport *agentViewport
    baseline map[int]bool
    staleReport bool
    plainPaste bool
    prefix,legacy bool
    legacyPrefix string
    sequence []byte
    paste,discardPaste bool
    startMatch,endMatch int
    staleStart bool
}
const pasteStart="\x1b[200~"
const pasteEnd="\x1b[201~"

// Host replies may outlive the startup polls over SSH. Match only the modes
// Janus queried. Prefixes let a fragmented reply survive the Escape timer.
type hostModeReply struct{mode,value int;partial bool}
var hostModeReplies=func()map[string]hostModeReply{
    replies:=map[string]hostModeReply{}
    add:=func(s string,reply hostModeReply){
        for i:=1;i<len(s);i++{replies[s[:i]]=hostModeReply{partial:true}}
        replies[s]=reply
    }
    for _,mode:=range terminalBaselineModes{
        for value:=0;value<=4;value++{
            add(fmt.Sprintf("\x1b[?%d;%d$y",mode,value),hostModeReply{mode:mode,value:value})
        }
    }
    // The viewport does not modify modifyOtherKeys, so no restore is needed.
    for value:=0;value<=2;value++{add(fmt.Sprintf("\x1b[>4;%dm",value),hostModeReply{})}
    return replies
}()

func(k *agentControlKeys)changeEpoch(){
    k.prefix=false
    if k.paste{k.discardPaste=true}
    // Only a host response can span the handshake or a control change.
    // Never replay buffered keys from the previous owner.
    if k.viewport!=nil&&hostModeReplies[string(k.sequence)].partial{k.staleReport=true;return}
    k.discardSequence()
}
func(k *agentControlKeys)discardSequence(){
    k.staleReport=false
    if len(k.sequence)>0&&strings.HasPrefix(pasteStart,string(k.sequence)){k.startMatch=len(k.sequence)}
    if k.startMatch>0{k.staleStart=true}
    k.sequence=nil
}
func(k *agentControlKeys)feed(data []byte,control bool)([]byte,[]string){
    var output []byte;var actions []string
    for _,b:=range data{
        send:=control&&(k.viewport==nil||k.viewport.scroll==nil&&k.viewport.grid!=nil)
        if k.viewport!=nil&&!k.paste&&len(k.sequence)>0&&hostModeReplies[string(k.sequence)].partial{
            // A separately typed Escape can immediately precede a reply.
            if b==27{
                if send&&!k.prefix&&!k.staleReport{output=append(output,k.sequence...)}
                k.sequence=[]byte{27};k.staleReport=false;continue
            }
            candidate:=append(k.sequence,b)
            if reply,ok:=hostModeReplies[string(candidate)];ok{
                if reply.partial{k.sequence=candidate;continue}
                if _,known:=k.baseline[reply.mode];!known&&k.baseline!=nil&&(reply.value==1||reply.value==2){
                    k.baseline[reply.mode]=reply.value==1
                }
                k.sequence=nil;k.staleReport=false
                continue
            }
            if k.staleReport{k.discardSequence()}
        }
        // An incomplete opener may already have been flushed as a standalone
        // Escape, or discarded on a control change. Still recognize its tail.
        if k.startMatch>0{
            if b==pasteStart[k.startMatch]{
                if send&&!k.staleStart{output=append(output,b)}
                k.startMatch++
                if k.startMatch==len(pasteStart){
                    k.paste=true;k.discardPaste=k.staleStart||!send;k.startMatch=0;k.staleStart=false
                }
                continue
            }
            k.startMatch=0;k.staleStart=false
        }
        if k.paste{
            if !send{k.discardPaste=true}
            if k.plainPaste{
                if b==pasteEnd[k.endMatch]{
                    k.endMatch++
                    if k.endMatch==len(pasteEnd){k.paste=false;k.plainPaste=false;k.endMatch=0}
                    continue
                }
                if !k.discardPaste{output=append(output,pasteEnd[:k.endMatch]...)}
                k.endMatch=0
                if b==27{k.endMatch=1;continue}
                if !k.discardPaste{output=append(output,b)}
                continue
            }
            if !k.discardPaste{output=append(output,b)}
            if b==pasteEnd[k.endMatch]{k.endMatch++}else if b==27{k.endMatch=1}else{k.endMatch=0}
            if k.endMatch==len(pasteEnd){k.paste=false;k.endMatch=0}
            continue
        }
        var sequence string
        if len(k.sequence)>0{
            k.sequence=append(k.sequence,b)
            if len(k.sequence)==2&&(b=='['||b=='P'||b==']'){continue}
            if k.viewport!=nil{
                if len(k.sequence)==2&&b=='O'{continue}
                if strings.HasPrefix(string(k.sequence),"\x1b[M")&&len(k.sequence)<6{continue}
            }
            stringReport:=len(k.sequence)>1&&(k.sequence[1]=='P'||k.sequence[1]==']')
            if stringReport&&b!=7&&!(b=='\\'&&len(k.sequence)>2&&k.sequence[len(k.sequence)-2]==27)&&len(k.sequence)<256{continue}
            if !stringReport&&!(k.viewport!=nil&&len(k.sequence)==6&&k.sequence[2]=='M')&&k.sequence[1]=='['&&(b<0x40||b>0x7e)&&len(k.sequence)<256{continue}
            sequence=string(k.sequence);k.sequence=nil
            switch sequence{
            case pasteStart:
                k.paste=true;k.discardPaste=!send||k.prefix
                k.plainPaste=k.viewport!=nil&&!k.viewport.screen.BracketedPaste
                if !k.plainPaste&&!k.discardPaste{output=append(output,sequence...)}
                continue
            case "\x1b[93;5u","\x1b[93;5:1u","\x1b[27;5;93~":b=29
            case "\x1b[113u","\x1b[113;1u":b='q'
            case "\x1b[109u","\x1b[109;1u":b='m'
            default:b=0
            }
        }else if b==27{k.sequence=[]byte{b};continue}
        if k.viewport!=nil&&!k.prefix&&sequence!=""{
            if k.viewport.navigate(sequence){continue}
            if k.viewport.screen.ApplicationCursor&&len(sequence)==3&&sequence[:2]=="\x1b["&&strings.ContainsRune("ABCDHF",rune(sequence[2])){sequence="\x1bO"+sequence[2:]}
        }
        if k.viewport!=nil&&k.viewport.scroll!=nil&&k.prefix&&b!='m'&&b!='q'{k.prefix=false;continue}
        if k.prefix&&b=='m'{k.prefix=false;k.legacyPrefix="";actions=append(actions,"mouse");continue}
        if k.legacy&&k.prefix{
            output=append(output,k.legacyPrefix...);k.prefix=false;k.legacyPrefix=""
        }
        if k.prefix{switch b{case 't':k.prefix=false;actions=append(actions,"takeover");case 'r':k.prefix=false;actions=append(actions,"release");case 'q':k.prefix=false;return nil,append(actions,"detach");case 29:k.prefix=false;if send{output=append(output,b)}};continue}
        if b==29{
            k.prefix=true
            if k.legacy{k.legacyPrefix=sequence;if sequence==""{k.legacyPrefix="\x1d"}}
            continue
        }
        if send{if sequence!=""{output=append(output,sequence...)}else{output=append(output,b)}}
    }
    for _,action:=range actions{if action!="mouse"{output=nil;break}}
    return output,actions
}

func(k *agentControlKeys)flush(control bool)[]byte{
    if k.viewport!=nil&&(len(k.sequence)>1||k.staleReport)&&hostModeReplies[string(k.sequence)].partial{return nil}
    pending:=k.sequence;k.sequence=nil
    if len(pending)>0&&strings.HasPrefix(pasteStart,string(pending)){
        k.startMatch=len(pending);k.staleStart=!control||k.prefix
    }
    if k.legacy&&k.prefix{
        pending=append([]byte(k.legacyPrefix),pending...);k.prefix=false;k.legacyPrefix=""
    }
    if k.viewport!=nil&&(k.viewport.scroll!=nil||k.viewport.grid==nil||len(pending)>1){return nil}
    if control&&!k.prefix{return pending};return nil
}
func writeAgentControlNotice(out io.Writer,role string){fmt.Fprintf(out,"\x1b]2;Janus %s | Ctrl-] then q: detach, t: take, r: release, m: mouse\a",role)}
