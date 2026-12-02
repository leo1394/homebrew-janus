package cli

// Ctrl-] reserves a small local command namespace only on multiplex servers.
// Ctrl-] t is explicit takeover intent; ordinary viewer input is discarded.
type agentControlKeys struct{prefix bool}
func(k *agentControlKeys)feed(data []byte,control bool)([]byte,[]string){
    var output []byte;var actions []string
    for _,b:=range data{
        if k.prefix{k.prefix=false;switch b{case 't':actions=append(actions,"takeover");case 'r':actions=append(actions,"release");case 'q':actions=append(actions,"detach");case 29:if control{output=append(output,b)};default:actions=append(actions,"help")};continue}
        if b==29{k.prefix=true;continue};if control{output=append(output,b)}
    }
    if len(actions)>0{output=nil}
    return output,actions
}
