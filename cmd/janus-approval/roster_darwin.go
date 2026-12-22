package main

import (
    "bufio"
    "errors"
    "io"
    "net"
    "net/http"
    "net/netip"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/approval"
)

// Each address has its own pairing window, pinned phone key, subscription
// and gate. Pairing alone never adds a vote to an existing device policy.
type phoneRoster struct{
    mu sync.RWMutex
    primary,local netip.Addr
    hubs map[netip.Addr]*approval.Hub
    dir,host,endpoint,relay string
    pairingID,previousEndpoint string
    cert []byte
}

func newRoster(primary,local netip.Addr,h *approval.Hub,dir,host,endpoint,relay string,cert []byte,id,previous string)(*phoneRoster,error){
    r:=&phoneRoster{primary:primary,local:local,hubs:map[netip.Addr]*approval.Hub{primary:h},dir:filepath.Join(dir,"approvers"),host:host,endpoint:endpoint,relay:relay,cert:cert,pairingID:id,previousEndpoint:previous}
    files,err:=os.ReadDir(r.dir)
    if os.IsNotExist(err){return r,nil}
    if err!=nil{return nil,err}
    for _,f:=range files{
        if !f.IsDir(){continue}
        if _,e:=os.Stat(filepath.Join(r.dir,f.Name(),"paired-phone"));os.IsNotExist(e){continue}
        ip,e:=netip.ParseAddr(f.Name());if e!=nil{return nil,e}
        if _,e=r.add(ip);e!=nil{return nil,e}
    }
    return r,nil
}

func(r *phoneRoster)add(ip netip.Addr)(*approval.Hub,error){
    r.mu.Lock()
    defer r.mu.Unlock()
    if ip==r.primary||ip==r.local||!netip.MustParsePrefix("100.64.0.0/10").Contains(ip){return nil,errors.New("invalid additional phone address")}
    if h:=r.hubs[ip];h!=nil{return h,nil}
    if len(r.hubs)>=16{return nil,errors.New("phone limit reached")}
    dir:=filepath.Join(r.dir,ip.String())
    if err:=os.MkdirAll(dir,0700);err!=nil{return nil,err}
    for _,path:=range []string{r.dir,dir}{
        if st,e:=os.Lstat(path);e!=nil||!st.IsDir()||st.Mode().Perm()&0077!=0{return nil,errors.New("unsafe phone directory")}
    }
    h,err:=approval.NewHub(dir,r.host,r.endpoint,r.relay,r.cert,nil)
    if err!=nil{return nil,err}
    if err=h.RequirePairing(r.pairingID,r.previousEndpoint);err!=nil{return nil,err}
    r.hubs[ip]=h
    return h,nil
}

func(r *phoneRoster)needsPairing()bool{
    r.mu.RLock()
    defer r.mu.RUnlock()
    for _,h:=range r.hubs{if h.NeedsPairing(){return true}}
    return false
}

func(r *phoneRoster)lookup(ip netip.Addr)*approval.Hub{
    r.mu.RLock();defer r.mu.RUnlock()
    return r.hubs[ip.Unmap()]
}

func(r *phoneRoster)gate(key string)*approval.Gate{
    r.mu.RLock();defer r.mu.RUnlock()
    for _,h:=range r.hubs{
        if g:=h.Gate();g!=nil&&g.KeyID()==key{return g}
    }
    return nil
}

func(r *phoneRoster)ServeHTTP(w http.ResponseWriter,req *http.Request){
    addr,e:=netip.ParseAddrPort(req.RemoteAddr)
    h:=r.lookup(addr.Addr())
    if e!=nil||h==nil{w.WriteHeader(403);return}
    h.ServeHTTP(w,req)
}

type rosterListener struct{net.Listener; roster *phoneRoster}
func(l rosterListener)Accept()(net.Conn,error){
    for{
        c,e:=l.Listener.Accept();if e!=nil{return nil,e}
        if peer,ok:=c.RemoteAddr().(*net.TCPAddr);ok&&l.roster.lookup(peer.AddrPort().Addr())!=nil{return c,nil}
        c.Close()
    }
}

type pairingConn struct{net.Conn;reader io.Reader}
func(c pairingConn)Read(b []byte)(int,error){return c.reader.Read(b)}
func(r *phoneRoster)pairMode(c net.Conn,mode approval.Transport){
    defer c.Close()
    c.SetDeadline(time.Now().Add(5*time.Second))
    reader:=bufio.NewReaderSize(c,64)
    raw,err:=reader.ReadSlice('\n')
    line:=string(raw)
    if err!=nil||len(line)>32{return}
    ip:=r.primary
    h:=r.lookup(ip)
    if mode==approval.RelayOnly&&line!="RELY\n"{return}
    if strings.HasPrefix(line,"ADD "){
        ip,err=netip.ParseAddr(strings.TrimSuffix(line[4:],"\n"))
        if err!=nil{return}
        h,err=r.add(ip);if err!=nil{return}
    }else if line!="PAIR\n"&&line!="RELY\n"{return}
    if ip!=r.primary||strings.HasPrefix(line,"ADD "){line="PAIR\n"}
    h.PairTerminal(pairingConn{c,io.MultiReader(strings.NewReader(line),reader)})
    if ip!=r.primary{
        r.mu.Lock()
        if _,err:=os.Stat(filepath.Join(r.dir,ip.String(),"paired-phone"));os.IsNotExist(err)&&r.hubs[ip]==h{delete(r.hubs,ip)}
        r.mu.Unlock()
    }
}
