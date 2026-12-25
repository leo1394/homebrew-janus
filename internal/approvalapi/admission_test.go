//go:build darwin || linux

package approvalapi

import (
    "bytes"
    "crypto/ed25519"
    "os"
    "path/filepath"
    "testing"
)

func TestNodeProof(t *testing.T){
    dir:=t.TempDir()
    path:=filepath.Join(dir,"relay-node")
    q:=NodeChallenge{Origin:"https://relay.example",Challenge:newToken()}
    if _,err:=q.Sign(path,false);err==nil{t.Fatal("lost identity silently replaced")}
    proof,err:=q.Sign(path,true)
    if err!=nil||!ed25519.Verify(proof.Node,q.Message(proof.Node),proof.Signature){t.Fatal("proof",err)}
    q.Challenge=newToken()
    next,err:=q.Sign(path,true)
    if err!=nil||!bytes.Equal(proof.Node,next.Node)||ed25519.Verify(proof.Node,q.Message(proof.Node),proof.Signature){t.Fatal("challenge binding")}
    if err=os.Chmod(path,0644);err!=nil{t.Fatal(err)}
    if _,err=q.Sign(path,true);err==nil{t.Fatal("public permissions accepted")}
    if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
    link:=filepath.Join(dir,"link")
    if err=os.Symlink(path,link);err!=nil{t.Fatal(err)}
    if _,err=q.Sign(link,true);err==nil{t.Fatal("symlink accepted")}
    if err=os.Truncate(path,0);err!=nil{t.Fatal(err)}
    if _,err=q.Sign(path,true);err==nil{t.Fatal("corrupt identity replaced")}
}

func TestAdditionalPhonesRequirePrivateChannel(t *testing.T){
    s:=HostStatus{RequiresPrivate:true,AddressConfig:true,Policy:HostPolicy{Mode:Private},PrivateEndpoint:"mac.example:28443",PrivateListen:"100.64.0.1:28443"}
    if _,err:=s.WithAddresses(RelayOnly,"https://relay.example","","",0);err==nil{t.Fatal("additional phone stranded")}
    if _,err:=s.WithAddresses(Dual,"https://relay.example","","",0);err!=nil{t.Fatal(err)}
}
