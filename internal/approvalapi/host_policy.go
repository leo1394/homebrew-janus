//go:build linux || darwin

package approvalapi

import (
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/netip"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "regexp"
    "runtime"
    "strconv"
    "syscall"
    "time"

    "crypto/rand"
    "encoding/base64"
    "net/url"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "golang.org/x/sys/unix"
)

// HostPolicy contains no credentials. The relay identity stays in the
// service account and the CLI never opens it.
type HostPolicy struct {
    Gateway bool `json:"gateway,omitempty"`
    Mode Transport `json:"mode"`
    Origin string `json:"relay_origin,omitempty"`
    PrivateEndpoint string `json:"private_endpoint,omitempty"`
    PrivateBind string `json:"private_bind,omitempty"`
    PairingID string `json:"pairing_id,omitempty"`
    PreviousEndpoint string `json:"previous_endpoint,omitempty"`
}

func(p HostPolicy)Valid()bool{
    if p.Mode==""||p.Origin!=""&&!validOrigin(p.Origin){return false}
    if p.Gateway{
        return p.Mode==RelayOnly&&p.Origin!=""&&p.PrivateEndpoint==""&&p.PrivateBind==""&&p.PreviousEndpoint==""&&validToken(p.PairingID)
    }
    if p.PairingID!=""{
        if !validToken(p.PairingID)||!validPrivate(p.PrivateEndpoint,p.PrivateBind){return false}
        addr,_:=netip.ParseAddrPort(p.PrivateBind)
        if !netip.MustParsePrefix("100.64.0.0/10").Contains(addr.Addr())||p.PrivateEndpoint==""{return false}
        if p.PreviousEndpoint!=""{
            name,port,err:=net.SplitHostPort(p.PreviousEndpoint)
            if err!=nil||!validDomain(name)||!regexp.MustCompile("^[0-9]{1,5}$").MatchString(port){return false}
        }
    }else if p.PrivateEndpoint!=""||p.PrivateBind!=""||p.PreviousEndpoint!=""{return false}
    _,err:=TransportPolicy(string(p.Mode),p.Origin)
    return err==nil
}

var unsafePolicy=errors.New("unsafe approval configuration or permissions")
var Busy=errors.New("approval service busy; finish pairing, pending approvals and sessions before changing transport")

type PolicyStore struct{
    path string
    uid,gid uint32
}

func SystemPolicy(uid,gid uint32)PolicyStore{
    path:="/etc/janus-transport/host.json"
    if runtime.GOOS=="darwin"{path="/private/etc/janus-transport/"+strconv.Itoa(int(uid))+".json"}
    return PolicyStore{path,uid,gid}
}

func(s PolicyStore)directory(create bool)error{
    dir:=filepath.Dir(s.path)
    if create{
        if err:=os.Mkdir(dir,0755);err==nil{
            if err=os.Chmod(dir,0755);err!=nil{return err}
        }else if !os.IsExist(err){return err}
    }
    st,err:=os.Lstat(dir)
    if err!=nil{return err}
    if !st.IsDir()||st.Sys().(*syscall.Stat_t).Uid!=0||st.Mode().Perm()&0022!=0{return unsafePolicy}
    return nil
}

func(s PolicyStore)Load()(HostPolicy,bool,error){
    var p HostPolicy
    if err:=s.directory(false);err!=nil{
        if os.IsNotExist(err){return p,false,nil}
        return p,false,err
    }
    f,err:=os.OpenFile(s.path,os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK,0)
    if os.IsNotExist(err){return p,false,nil}
    if err!=nil{return p,false,err}
    defer f.Close()
    st,err:=f.Stat()
    if err!=nil||!st.Mode().IsRegular()||st.Size()>2048{return p,false,unsafePolicy}
    stat:=st.Sys().(*syscall.Stat_t)
    if stat.Uid!=0||stat.Nlink!=1{return p,false,unsafePolicy}
    if runtime.GOOS=="darwin"{
        if st.Mode().Perm()!=0600{return p,false,unsafePolicy}
    }else if stat.Gid!=s.gid||st.Mode().Perm()!=0640{return p,false,unsafePolicy}
    data,err:=io.ReadAll(io.LimitReader(f,2049))
    if err!=nil||json.Unmarshal(data,&p)!=nil||!p.Valid(){return HostPolicy{},false,unsafePolicy}
    canonical,_:=json.Marshal(p)
    if !bytes.Equal(data,append(canonical,'\n')){return HostPolicy{},false,unsafePolicy}
    return p,true,nil
}

func(s PolicyStore)Save(p HostPolicy)error{
    if os.Geteuid()!=0||s.uid==0||!p.Valid(){return unsafePolicy}
    if err:=s.directory(true);err!=nil{return err}
    if _,_,err:=s.Load();err!=nil{return err}
    f,err:=os.CreateTemp(filepath.Dir(s.path),".policy-")
    if err!=nil{return err}
    defer os.Remove(f.Name())
    defer f.Close()
    if err=json.NewEncoder(f).Encode(p);err!=nil{return err}
    if runtime.GOOS=="darwin"{
        account,err:=user.LookupId(strconv.Itoa(int(s.uid)))
        if err!=nil{return unsafePolicy}
        if err=f.Chmod(0600);err!=nil{return err}
        if err=exec.Command("/bin/chmod","+a","user:"+account.Username+" allow read",f.Name()).Run();err!=nil{return unsafePolicy}
    }else{
        if err=f.Chown(0,int(s.gid));err!=nil{return err}
        if err=f.Chmod(0640);err!=nil{return err}
    }
    if err=f.Sync();err!=nil{return err}
    if err=f.Close();err!=nil{return err}
    return os.Rename(f.Name(),s.path)
}

func(s PolicyStore)Restore(previous HostPolicy,exists bool)error{
    if exists{return s.Save(previous)}
    if os.Geteuid()!=0{return unsafePolicy}
    if err:=s.directory(false);err!=nil{return err}
    return os.Remove(s.path)
}

// An absent file permits migration from the original service environment.
// Invalid or unreadable policies never fall back to the environment.
func ServicePolicy()(HostPolicy,bool,error){
    p,saved,err:=SystemPolicy(uint32(os.Getuid()),uint32(os.Getgid())).Load()
    if err!=nil||saved{return p,saved,err}
    origin:=os.Getenv("JANUS_RELAY_ORIGIN")
    mode,err:=TransportPolicy(os.Getenv("JANUS_APPROVAL_TRANSPORT"),origin)
    return HostPolicy{Mode:mode,Origin:origin},false,err
}

type HostStatus struct{
    Protocol int
    Version string
    Policy HostPolicy
    Saved bool
    PID int
    RelayNode bool
    RequiresPrivate bool
    PairingRequired bool
    AddressConfig bool
    PrivateEndpoint string
    PrivateListen string
}

// Older services do not report either address. Never display unchecked
// strings from a user-owned status socket in a privileged terminal.
func(s HostStatus)Valid()bool{
    if s.PID<=1{return false}
    if s.Policy.Gateway&&!s.Saved{
        return s.Policy==(HostPolicy{Gateway:true})&&s.RelayNode&&s.PrivateEndpoint==""&&s.PrivateListen==""&&!s.AddressConfig
    }
    if !s.Policy.Valid(){return false}
    if s.Policy.Gateway{return s.PrivateListen==""&&s.PrivateEndpoint==""&&!s.AddressConfig&&s.Saved&&s.RelayNode}
    if s.PrivateListen==""{return s.PrivateEndpoint==""&&!s.AddressConfig}
    if s.Policy.PairingID!=""&&(s.Policy.PrivateEndpoint!=s.PrivateEndpoint||s.Policy.PrivateBind!=s.PrivateListen){return false}
    return validPrivate(s.PrivateEndpoint,s.PrivateListen)
}

var dnsName=regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?([.][a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$")

func validDomain(name string)bool{return len(name)<=253&&dnsName.MatchString(name)}

func validPrivate(endpoint,listen string)bool{
    addr,err:=netip.ParseAddrPort(listen)
    if err!=nil||addr.Port()==0||addr.Addr().Zone()!=""{return false}
    if endpoint==""{return true}
    name,port,err:=net.SplitHostPort(endpoint)
    return err==nil&&port==strconv.Itoa(int(addr.Port()))&&validDomain(name)
}

// An address change creates a new pairing generation even when changing
// back to an earlier endpoint. Pure mode changes preserve the generation.
func(s HostStatus)WithAddresses(mode Transport,origin,domain,bind string,port int)(HostPolicy,error){
    if mode==RelayOnly&&s.RequiresPrivate{return HostPolicy{},errors.New("additional private approvers require private or dual")}
    p:=s.Policy
    p.Mode=mode
    if origin!=""{p.Origin=origin}
    if p.Gateway{
        if !s.Saved{p.PairingID=newToken()}
        if domain!=""||bind!=""||port!=0||!p.Valid(){return HostPolicy{},errors.New("gateway-only installation requires relay and an HTTPS origin")}
        if s.Saved&&p.Origin!=s.Policy.Origin{p.PairingID=newToken()}
        return p,nil
    }
    if !p.Valid(){return HostPolicy{},errors.New("choose private, relay or dual; relay and dual require a configured HTTPS relay origin")}
    if p.Origin==s.Policy.Origin&&domain==""&&bind==""&&port==0{return p,nil}
    if !s.AddressConfig{return HostPolicy{},errors.New("upgrade janus-approval before changing transport addresses")}
    addr,err:=netip.ParseAddrPort(s.PrivateListen)
    if err!=nil{return HostPolicy{},unsafePolicy}
    if domain==""{domain,_,_=net.SplitHostPort(s.PrivateEndpoint)}
    if !validDomain(domain){return HostPolicy{},errors.New("use the private DNS name covered by the approval certificate")}
    if bind==""{bind=addr.Addr().String()}
    ip,err:=netip.ParseAddr(bind)
    if err!=nil||!netip.MustParsePrefix("100.64.0.0/10").Contains(ip){return HostPolicy{},errors.New("private bind requires the host's Tailscale IPv4 address")}
    if port==0{port=int(addr.Port())}
    if port<1||port>65535{return HostPolicy{},errors.New("private port must be between 1 and 65535")}
    endpoint:=net.JoinHostPort(domain,strconv.Itoa(port))
    listen:=netip.AddrPortFrom(ip,uint16(port)).String()
    if p.Origin==s.Policy.Origin&&endpoint==s.PrivateEndpoint&&listen==s.PrivateListen{return p,nil}
    p.PrivateEndpoint,p.PrivateBind=endpoint,listen
    p.PairingID=newToken()
    if !s.PairingRequired||p.PreviousEndpoint==""{p.PreviousEndpoint=s.PrivateEndpoint}
    if !p.Valid(){return HostPolicy{},unsafePolicy}
    return p,nil
}

func(p HostPolicy)PrivateConfig(domain,listen string)(string,string){
    if p.PrivateBind==""{return domain,listen}
    name,_,_:=net.SplitHostPort(p.PrivateEndpoint)
    return name,p.PrivateBind
}

// The same inode survives a restart. Each local approval connection takes
// a separate shared lock before dispatch and keeps it until its handler ends.
func TransportLock(dir string,uid uint32,exclusive bool)(*os.File,error){
    flags,lock:=os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK,unix.LOCK_SH
    if exclusive{lock=unix.LOCK_EX}else{flags|=os.O_CREATE}
    f,err:=os.OpenFile(filepath.Join(dir,"transport.lock"),flags,0600)
    if err!=nil{return nil,err}
    st,err:=f.Stat()
    if err!=nil||!st.Mode().IsRegular()||st.Mode().Perm()!=0600||st.Sys().(*syscall.Stat_t).Uid!=uid||st.Sys().(*syscall.Stat_t).Nlink!=1{
        f.Close()
        return nil,unsafePolicy
    }
    if err=unix.Flock(int(f.Fd()),lock|unix.LOCK_NB);err!=nil{
        f.Close()
        if errors.Is(err,unix.EWOULDBLOCK){return nil,Busy}
        return nil,err
    }
    return f,nil
}

func Dispatch(dir string,c net.Conn,handle func(net.Conn))bool{
    lock,err:=TransportLock(dir,uint32(os.Getuid()),false)
    if err!=nil{c.Close();return false}
    go func(){defer lock.Close();handle(c)}()
    return true
}

func PublishStatus(dir string,p HostPolicy,saved bool,endpoint,listen string,needsPairing func()bool)(net.Listener,error){
    return PublishRosterStatus(dir,p,saved,endpoint,listen,needsPairing,func()bool{return false})
}

func PublishRosterStatus(dir string,p HostPolicy,saved bool,endpoint,listen string,needsPairing,requiresPrivate func()bool)(net.Listener,error){
    lock,err:=TransportLock(dir,uint32(os.Getuid()),false)
    if err!=nil&&!errors.Is(err,Busy){return nil,err}
    if lock!=nil{lock.Close()}
    path:=filepath.Join(dir,"transport.sock")
    if st,e:=os.Lstat(path);e==nil{
        if st.Mode()&os.ModeSocket==0{return nil,unsafePolicy}
        if err=os.Remove(path);err!=nil{return nil,err}
    }else if !os.IsNotExist(e){return nil,e}
    l,err:=net.Listen("unix",path)
    if err!=nil{return nil,err}
    if err=os.Chmod(path,0600);err!=nil{l.Close();return nil,err}
    node:=NodePath(dir)
    go func(){
        for{
            c,err:=l.Accept()
            if err!=nil{return}
            c.SetDeadline(time.Now().Add(time.Second))
            st,e:=os.Lstat(node)
            ready:=e==nil&&st.Mode().IsRegular()&&st.Size()==32
            _=json.NewEncoder(c).Encode(HostStatus{Protocol:Protocol,Version:metadata.Version,Policy:p,Saved:saved,PID:os.Getpid(),RelayNode:ready,RequiresPrivate:requiresPrivate(),PrivateEndpoint:endpoint,PrivateListen:listen,AddressConfig:!p.Gateway,PairingRequired:needsPairing()})
            go answerChallenge(c.(*net.UnixConn),node,p)
        }
    }()
    return l,nil
}

func validOrigin(s string)bool{
    u,err:=url.Parse(s)
    return err==nil&&len(s)<=320&&u.Scheme=="https"&&u.Hostname()!=""&&
        s=="https://"+u.Host+u.Path&&regexp.MustCompile("^[a-z0-9.-]+(:[0-9]{1,5})?(/[a-z0-9_-]+)*$").MatchString(u.Host+u.Path)
}

func newToken()string{
    b:=make([]byte,32)
    rand.Read(b)
    return base64.RawURLEncoding.EncodeToString(b)
}

func validToken(s string)bool{
    b,err:=base64.RawURLEncoding.Strict().DecodeString(s)
    return err==nil&&len(b)==32&&len(s)==43
}

