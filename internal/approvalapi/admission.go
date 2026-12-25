//go:build linux || darwin

package approvalapi

import (
    "crypto/ed25519"
    "crypto/rand"
    "crypto/sha256"
    "encoding/json"
    "fmt"
    "io"
    "net"
    "os"
    "path/filepath"
    "runtime"
    "syscall"

    "golang.org/x/sys/unix"
)

// Preserve Linux administrator-provisioned keys. New identities live in
// the writable service state directory, never in the privileged CLI.
func NodePath(dir string)string{
    if runtime.GOOS=="linux"{
        const old="/etc/janus-approval/relay-node"
        if _,err:=os.Lstat(old);!os.IsNotExist(err){return old}
    }
    return filepath.Join(dir,"relay-node")
}

type NodeChallenge struct{
    Origin,Challenge string
    Gateway bool
}

type NodeProof struct{
    Node ed25519.PublicKey
    Signature []byte
}

func(q NodeChallenge)Message(node ed25519.PublicKey)[]byte{
    return fmt.Appendf(nil,"janus-admission-v1|%s|%x|%t|%s",q.Origin,sha256.Sum256(node),q.Gateway,q.Challenge)
}

func(q NodeChallenge)Sign(path string,allowCreate bool)(NodeProof,error){
    var empty NodeProof
    if !validOrigin(q.Origin)||!validToken(q.Challenge){return empty,unsafePolicy}
    if _,err:=os.Lstat(path);os.IsNotExist(err)&&allowCreate{
        seed:=make([]byte,ed25519.SeedSize)
        defer clear(seed)
        rand.Read(seed)
        f,e:=os.CreateTemp(filepath.Dir(path),".relay-node-")
        if e!=nil{return empty,e}
        defer os.Remove(f.Name())
        _,e=f.Write(seed)
        if e==nil{e=f.Sync()}
        if err=f.Close();e!=nil||err!=nil{return empty,unsafePolicy}
        if err=os.Link(f.Name(),path);err!=nil{return empty,unsafePolicy}
        if err=os.Remove(f.Name());err!=nil{return empty,unsafePolicy}
    }
    f,err:=os.OpenFile(path,os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK,0)
    if err!=nil{return empty,err}
    defer f.Close()
    st,err:=f.Stat()
    if err!=nil||!st.Mode().IsRegular()||st.Size()!=32||st.Sys().(*syscall.Stat_t).Nlink!=1{return empty,unsafePolicy}
    owner:=st.Sys().(*syscall.Stat_t).Uid
    if runtime.GOOS=="linux"&&path=="/etc/janus-approval/relay-node"{
        if owner!=0||st.Mode().Perm()&0037!=0{return empty,unsafePolicy}
    }else if owner!=uint32(os.Getuid())||st.Mode().Perm()!=0600{return empty,unsafePolicy}
    seed:=make([]byte,ed25519.SeedSize)
    defer clear(seed)
    if _,err=io.ReadFull(f,seed);err!=nil{return empty,err}
    key:=ed25519.NewKeyFromSeed(seed)
    defer clear(key)
    node:=key.Public().(ed25519.PublicKey)
    return NodeProof{node,ed25519.Sign(key,q.Message(node))},nil
}

// Only root can request a domain-separated proof after reading status.
func answerChallenge(c *net.UnixConn,path string,p HostPolicy){
    defer c.Close()
    raw,err:=c.SyscallConn()
    if err!=nil{return}
    root:=false
    if raw.Control(func(fd uintptr){
        uid,e:=socketPeerUID(int(fd))
        root=e==nil&&uid==0
    })!=nil||!root{return}
    var q NodeChallenge
    if json.NewDecoder(io.LimitReader(c,1024)).Decode(&q)!=nil||q.Gateway!=p.Gateway{return}
    proof,err:=q.Sign(path,!p.Gateway&&p.Mode==Private&&p.Origin=="")
    if err==nil{_=json.NewEncoder(c).Encode(proof)}
}
