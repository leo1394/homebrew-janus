//go:build linux || darwin

package approvalapi

import (
    "encoding/json"
    "errors"
    "net"
    "os"
    "path/filepath"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/relay"
)

func TestHostPolicy(t *testing.T){
    for _,p:=range []HostPolicy{{Mode:Private,Origin:""},{Mode:Dual,Origin:"https://relay.example"},{Mode:RelayOnly,Origin:"https://relay.example:443"}}{
        if !p.Valid(){t.Fatal("valid policy rejected")}
    }
    for _,p:=range []HostPolicy{{Mode:"",Origin:""},{Mode:Dual,Origin:""},{Mode:RelayOnly,Origin:"http://relay.example"},{Mode:Dual,Origin:"https://user@host"},{Mode:Private,Origin:"https://host?secret"},{Mode:Transport("bad"),Origin:""}}{
        if p.Valid(){t.Fatal("invalid policy accepted")}
    }
    if os.Geteuid()!=0{
        s:=PolicyStore{filepath.Join(t.TempDir(),"config"),1,1}
        if s.Save(HostPolicy{Mode:Private,Origin:""})==nil{t.Fatal("non-root save")}
        if _,_,err:=s.Load();err==nil{t.Fatal("trusted user-owned directory")}
    }
}

func TestApprovalRestartExclusion(t *testing.T){
    dir:=t.TempDir()
    uid:=uint32(os.Getuid())
    a,err:=TransportLock(dir,uid,false);if err!=nil{t.Fatal(err)}
    b,err:=TransportLock(dir,uid,false);if err!=nil{t.Fatal(err)}
    a.Close()
    if _,err=TransportLock(dir,uid,true);!errors.Is(err,Busy){t.Fatal("restart interrupted active work")}
    b.Close()
    edit,err:=TransportLock(dir,uid,true);if err!=nil{t.Fatal(err)}
    defer edit.Close()
    if _,err=TransportLock(dir,uid,true);!errors.Is(err,Busy){t.Fatal("concurrent edit")}
    if _,err=TransportLock(dir,uid,false);!errors.Is(err,Busy){t.Fatal("new session during restart")}
    edit.Close()
    c,err:=TransportLock(dir,uid,false);if err!=nil{t.Fatal(err)}
    c.Close()
}

func TestTransportStatusDuringRestart(t *testing.T){
    dir,err:=os.MkdirTemp("/tmp","janus-host-");if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(dir)
    p:=HostPolicy{Mode:Private,Origin:""}
    l,err:=PublishStatus(dir,p,false,"host.example:28443","100.64.0.1:28443",func()bool{return false});if err!=nil{t.Fatal(err)}
    l.Close()
    edit,err:=TransportLock(dir,uint32(os.Getuid()),true);if err!=nil{t.Fatal(err)}
    defer edit.Close()
    l,err=PublishStatus(dir,p,true,"host.example:28443","100.64.0.1:28443",func()bool{return false});if err!=nil{t.Fatal(err)}
    defer l.Close()
    c,err:=net.Dial("unix",filepath.Join(dir,"transport.sock"));if err!=nil{t.Fatal(err)}
    defer c.Close()
    var s HostStatus
    if json.NewDecoder(c).Decode(&s)!=nil||s.Policy!=p||!s.Saved||s.RelayNode||!s.Valid(){t.Fatal("status mismatch")}
    if s.PrivateEndpoint!="host.example:28443"||s.PrivateListen!="100.64.0.1:28443"{t.Fatal("missing private addresses")}
    for _,bad:=range []string{"host.example:80","user@host.example:28443","host.example\n:28443","host.example/path:28443"}{
        s.PrivateEndpoint=bad
        if s.Valid(){t.Fatal("invalid endpoint accepted")}
    }
    s.PrivateEndpoint=""
    s.PrivateListen="bad"
    if s.Valid(){t.Fatal("invalid bind accepted")}
    s.PrivateListen=""
    s.AddressConfig=false
    if !s.Valid(){t.Fatal("legacy service rejected")}
}

func TestTransportPolicyEncoding(t *testing.T){
    old:=HostPolicy{Mode:Dual,Origin:"https://relay.example"}
    original,_:=json.Marshal(old)
    if string(original)!="{\"mode\":\"dual\",\"relay_origin\":\"https://relay.example\"}"{t.Fatal("old protected file no longer canonical")}
    s:=HostStatus{AddressConfig:true,Policy:old,PrivateEndpoint:"host.example:28443",PrivateListen:"100.64.0.1:28443"}
    p,err:=s.WithAddresses(Dual,"","","",29443)
    if err!=nil{t.Fatal(err)}
    data,err:=json.Marshal(p)
    var saved HostPolicy
    if err!=nil||relay.Decode(data,&saved)!=nil||saved!=p||!saved.Valid(){t.Fatal("failed to round trip protected addresses")}
    saved.PrivateBind="100.64.0.1:12345"
    if saved.Valid(){t.Fatal("port mismatch accepted")}
    saved.PrivateBind="0.0.0.0:29443"
    if saved.Valid(){t.Fatal("wildcard accepted")}
}
