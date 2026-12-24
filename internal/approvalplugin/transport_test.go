//go:build darwin || linux

package approvalplugin

import (
    "errors"
    "os"
    "strings"
    "testing"

    approval "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

func TestShowApprovalTransportAddresses(t *testing.T){
    const origin="https://relay.example"
    for _,tc:=range []struct{
        mode approval.Transport
        origin,direct,relay string
    }{
        {approval.Private,"","enabled","disabled"},
        {approval.Private,origin,"enabled","disabled"},
        {approval.RelayOnly,origin,"disabled","enabled"},
        {approval.Dual,origin,"enabled","enabled"},
    }{
        s:=approval.HostStatus{Saved:true,PID:42,PrivateEndpoint:"host.example:28443",PrivateListen:"100.64.0.1:28443",
            Policy:approval.HostPolicy{Mode:tc.mode,Origin:tc.origin}}
        var out strings.Builder
        if !s.Valid()||printTransport(&out,s)!=nil{t.Fatal("status unavailable")}
        want:=tc.origin
        if want==""{want="not configured"}
        for _,line:=range []string{"Transport: "+string(tc.mode),"Configuration: protected",
            "Private direct: "+tc.direct,"Private endpoint: https://host.example:28443",
            "Private bind: 100.64.0.1:28443","Relay: "+tc.relay,"Relay origin: "+want}{
            if !strings.Contains(out.String(),line+"\n"){t.Fatalf("missing %q in %q",line,out.String())}
        }
    }
}

func TestShowLegacyTransportAddresses(t *testing.T){
    s:=approval.HostStatus{PID:2,Policy:approval.HostPolicy{Mode:approval.Private}}
    var out strings.Builder
    if printTransport(&out,s)!=nil||!strings.Contains(out.String(),"Private endpoint: not reported"){t.Fatal("old status must not imply missing configuration")}
    s.PrivateListen="100.64.0.1:443"
    out.Reset()
    if printTransport(&out,s)!=nil||!strings.Contains(out.String(),"Private endpoint: not configured"){t.Fatal("do not invent a TLS address from the bind address")}
}

func TestTransportAddressChanges(t *testing.T){
    original:=approval.HostStatus{AddressConfig:true,PID:2,Saved:true,PrivateEndpoint:"builder.test:28443",PrivateListen:"100.64.0.1:28443",
        Policy:approval.HostPolicy{Mode:approval.Dual,Origin:"https://relay.test"}}
    for _,o:=range []transportOptions{{},{port:28443},{endpoint:"https://builder.test:28443"},{bind:"100.64.0.1"},{address:"BUILDER.TEST"},{origin:"https://relay.test"}}{
        p,err:=o.policy(original,"private")
        if err!=nil||p.PairingID!=""||p.Mode!=approval.Private{t.Fatal("same addresses forced new pairing")}
    }
    for _,o:=range []transportOptions{{address:"new.test"},{address:"100.64.0.2"},{port:29443},{bind:"100.64.0.2:30443"},{endpoint:"https://new.test:30443"},{origin:"https://other.test"}}{
        p,err:=o.policy(original,"dual")
        if err!=nil||p.PairingID==""||p.PreviousEndpoint!=original.PrivateEndpoint||!p.Valid(){t.Fatal("pairing generation not advanced",err)}
        s:=original
        s.Policy=p
        s.PrivateEndpoint,s.PrivateListen,s.PairingRequired=p.PrivateEndpoint,p.PrivateBind,true
        if !s.Valid(){t.Fatal("changed status invalid")}
        next,err:=o.policy(s,"dual")
        if err!=nil||next!=p{t.Fatal("repeated config changed pairing")}
        next,err=(transportOptions{origin:original.Policy.Origin,endpoint:"https://builder.test:28443",bind:"100.64.0.1"}).policy(s,"dual")
        if err!=nil||next.PairingID==""||next.PairingID==p.PairingID{t.Fatal("restored address revived prior generation")}
        var out strings.Builder
        if printTransport(&out,s)!=nil||!strings.Contains(out.String(),"Pairing: required")||!strings.Contains(out.String(),"--transport relay"){t.Fatal("missing pairing guidance")}
    }
    for _,o:=range []transportOptions{{port:-1},{port:65536},{address:"0.0.0.0"},{bind:"127.0.0.1:22"},{endpoint:"https://user@host:443"},{address:"domain/extra"},{endpoint:"http://example:443"},{endpoint:"https://example:0"},{bind:"100.64.0.1:443",port:444},{origin:"http://relay.test"}}{
        if _,err:=o.policy(original,"dual");err==nil{t.Fatal("accepted unsafe address")}
    }
    updated,err:=(transportOptions{address:"host.example",bind:"100.64.0.5",port:29443}).policy(original,"dual")
    host,listen:=updated.PrivateConfig("builder.test","100.64.0.1:28443")
    if err!=nil||host!="host.example"||listen!="100.64.0.5:29443"||updated.PrivateEndpoint!="host.example:29443"{t.Fatal("overrides did not apply")}
}

func TestApprovalAddressUsesOnlyEnabledChannels(t *testing.T){
    const origin="https://relay.example"
    const endpoint="host.example:28443"
    for _,tc:=range []struct{
        mode approval.Transport
        endpoint,origin string
        want bool
    }{
        {approval.Private,"","",false},
        {approval.Private,"",origin,false},
        {approval.Private,endpoint,"",true},
        {approval.RelayOnly,endpoint,"",false},
        {approval.RelayOnly,"",origin,true},
        {approval.Dual,"","",false},
        {approval.Dual,"",origin,true},
        {approval.Dual,endpoint,origin,true},
    }{
        s:=approval.HostStatus{Policy:approval.HostPolicy{Mode:tc.mode,Origin:tc.origin},PrivateEndpoint:tc.endpoint,PrivateListen:"100.64.0.1:28443"}
        if hasApprovalAddress(s)!=tc.want{t.Fatal(tc)}
    }
}

func TestPolicyTransportLock(t *testing.T){
    dir,err:=os.MkdirTemp("/tmp","janus-policy-")
    if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(dir)
    h:=transportHost{dir:dir,uid:uint32(os.Getuid())}
    if _,err=h.lockApprovalAddress();!errors.Is(err,ErrService){t.Fatal("missing service",err)}
    listener,err:=approval.PublishStatus(dir,approval.HostPolicy{Mode:approval.Private},true,"host.example:28443","100.64.0.1:28443",func()bool{return true})
    if err!=nil{t.Fatal(err)}
    if _,err=h.lockApprovalAddress();!errors.Is(err,ErrPairing){t.Fatal("stale pairing accepted",err)}
    listener.Close()
    for _,endpoint:=range []string{"","host.example:28443"}{
        l,err:=approval.PublishStatus(dir,approval.HostPolicy{Mode:approval.Private},true,endpoint,"100.64.0.1:28443",func()bool{return false})
        if err!=nil{t.Fatal(err)}
        lock,err:=h.lockApprovalAddress()
        l.Close()
        if endpoint==""{
            if !errors.Is(err,ErrAddress){t.Fatal("bind address alone is insufficient",err)}
        }else{
            if err!=nil{t.Fatal(err)}
            if _,err=approval.TransportLock(dir,h.uid,true);!errors.Is(err,approval.Busy){t.Fatal("address could change during authorization",err)}
            lock.Close()
        }
        change,err:=approval.TransportLock(dir,h.uid,true)
        if err!=nil{t.Fatal("leaked policy lock",err)}
        change.Close()
    }
}

func TestGatewayBootstrapWithoutPrivateEndpoint(t *testing.T){
    s:=approval.HostStatus{Policy:approval.HostPolicy{Gateway:true},RelayNode:true,PID:41,PairingRequired:true}
    if !s.Valid()||s.Policy.Valid()||hasApprovalAddress(s){t.Fatal("bootstrap state must not permit remote approval")}
    var setup strings.Builder
    if printTransport(&setup,s)!=nil||!strings.Contains(setup.String(),"sudo "+gatewayCLI+" approval transport set relay"){t.Fatal("setup must use the installed gateway CLI")}
    opts:=transportOptions{origin:"https://relay.example"}
    p,err:=opts.policy(s,"relay")
    if err!=nil||!p.Valid()||!p.Gateway||p.PairingID==""{t.Fatal("gateway bootstrap",err)}
    s.Policy,s.Saved=p,true
    if !s.Valid()||!hasApprovalAddress(s){t.Fatal("gateway does not require a private bind")}
    if same,err:=opts.policy(s,"relay");err!=nil||same!=p{t.Fatal("pairing unexpectedly invalidated")}
    if changed,err:=(transportOptions{origin:"https://other.example"}).policy(s,"relay");err!=nil||changed.PairingID==p.PairingID{t.Fatal("origin change retained old pairing")}
    if _,err:=opts.policy(s,"dual");err==nil{t.Fatal("private interface required for dual")}
    var out strings.Builder
    if printTransport(&out,s)!=nil||!strings.Contains(out.String(),"Push provider: gateway")||!strings.Contains(out.String(),"Private bind: disabled"){t.Fatal("gateway status")}
    const pair="\"$HOME/Library/Application Support/JanusApproval/janus\" approval pair --transport relay --inline"
    if !strings.Contains(out.String(),"\n  "+pair+"\n")||strings.Contains(out.String(),"sudo "+pair){t.Fatal("pairing must use the per-user CLI without sudo")}
    s.PairingRequired=false
    out.Reset()
    if printTransport(&out,s)!=nil||strings.Contains(out.String(),"approval pair"){t.Fatal("pairing prompt after successful registration")}
}
