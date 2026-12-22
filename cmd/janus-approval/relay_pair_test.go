package main

import (
    "strings"
    "testing"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

func TestRelayPairTerminalQR(t *testing.T){
    plain:="janus://pair/host.example:28443/"+strings.Repeat("a",64)+"/"+strings.Repeat("_",32)
    invite:="J2|https://relay.example|"+strings.Repeat("A",87)+"=|"+strings.Repeat("+",43)+"=|"+strings.Repeat("-",43)+"|"+plain+"|1800000000"
    if !api.ValidPairInvite("RELY",[]byte(invite))||api.ValidPairInvite("PAIR",[]byte(invite))||
        !api.ValidPairInvite("PAIR",[]byte(plain))||api.ValidPairInvite("RELY",[]byte(plain)){t.Fatal("wrong transport")}
    for _,bad:=range []string{"J2|",invite+"\n",invite+"|",invite+"\x1b",invite+strings.Repeat("X",1025-len(invite))}{
        if api.ValidPairInvite("RELY",[]byte(bad)){t.Fatal("invalid input")}
    }
    code,err:=pairingQR(invite)
    if err!=nil{t.Fatal(err)}
    if image,err:=inlinePairingQR(code);err!=nil||!strings.HasPrefix(image,"\x1b]1337;File="){t.Fatal("inline")}
}
