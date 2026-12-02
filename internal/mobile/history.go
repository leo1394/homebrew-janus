package mobile

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "strings"
    "strconv"
    "sync"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/store"
    "golang.org/x/sys/unix"
)

type Network struct{SSID string `json:"ssid"`; Interface string `json:"interface"`; Subnet string `json:"subnet"`}
func(n Network)Key()string{if n.SSID==""||n.Subnet==""{return ""};sum:=sha256.Sum256([]byte(n.SSID+"\x00"+n.Interface+"\x00"+n.Subnet));return hex.EncodeToString(sum[:])}
type History struct{Medium string `json:"medium,omitempty"`;ID string `json:"id"`;Name string `json:"name"`;Platform string `json:"platform"`;Network Network `json:"network"`;Endpoint string `json:"endpoint"`;LastSuccess time.Time `json:"lastSuccess"`}
type historyFile struct{Version int `json:"version"`;Entries []History `json:"entries"`}
func(r *Runtime)Network(ctx context.Context)Network{
    tool,e:=r.Tool("networksetup");if e!=nil{return Network{}}
    data,e:=r.Run(ctx,tool,"-listallhardwareports");if e!=nil{return Network{}};iface:="";wifi:=false
    for _,line:=range strings.Split(string(data),"\n"){if strings.HasPrefix(line,"Hardware Port:"){wifi=strings.Contains(line,"Wi-Fi")||strings.Contains(line,"AirPort")};if wifi&&strings.HasPrefix(line,"Device: "){iface=strings.TrimSpace(strings.TrimPrefix(line,"Device: "));break}}
    if !validID(iface){return Network{}}
    data,e=r.Run(ctx,tool,"-getairportnetwork",iface);if e!=nil{return Network{}};value:=strings.TrimSpace(string(data));const prefix="Current Wi-Fi Network: "
    if !strings.HasPrefix(value,prefix){return Network{}};ssid:=strings.TrimPrefix(value,prefix);if ssid==""||strings.EqualFold(ssid,"<redacted>")||strings.EqualFold(ssid,"unknown")||len(ssid)>128||Safe(ssid)!=ssid{return Network{}}
    nic,e:=net.InterfaceByName(iface);if e!=nil{return Network{}};addrs,e:=nic.Addrs();if e!=nil{return Network{}}
    for _,a:=range addrs{ip,subnet,e:=net.ParseCIDR(a.String());if e==nil&&ip.To4()!=nil{return Network{ssid,iface,subnet.String()}}};return Network{}
}
func endpoint(value string)bool{host,port,e:=net.SplitHostPort(value);if e!=nil||net.ParseIP(host)==nil{return false};p,e:=strconv.Atoi(port);return e==nil&&p>0&&p<=65535}
func(r *Runtime)LoadHistory()([]History,error){
    dir:=filepath.Join(r.Root,"mobile");st,e:=os.Lstat(dir);if errors.Is(e,os.ErrNotExist){return nil,nil};if e!=nil{return nil,e}
    stat,ok:=st.Sys().(*syscall.Stat_t);if !ok||!st.IsDir()||st.Mode()&os.ModeSymlink!=0||st.Mode().Perm()&0077!=0||stat.Uid!=uint32(os.Getuid()){return nil,errors.New("unsafe mobile history directory")}
    fd,e:=syscall.Open(filepath.Join(dir,"history.json"),syscall.O_RDONLY|syscall.O_NOFOLLOW|unix.O_CLOEXEC,0);if errors.Is(e,os.ErrNotExist){return nil,nil};if e!=nil{return nil,e}
    f:=os.NewFile(uintptr(fd),"history");defer f.Close();st,e=f.Stat();if e!=nil{return nil,e};stat,ok=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||stat.Uid!=uint32(os.Getuid())||st.Size()>1024*1024{return nil,errors.New("unsafe mobile history file")}
    data,e:=io.ReadAll(io.LimitReader(f,1024*1024+1));if e!=nil{return nil,e};var doc historyFile
    if json.Unmarshal(data,&doc)!=nil||doc.Version!=1||len(doc.Entries)>128{return nil,errors.New("invalid mobile history")}
    for _,h:=range doc.Entries{if !validID(h.ID)||(h.Platform!="android"&&h.Platform!="ios")||(h.Endpoint!=""&&(!(endpoint(h.Endpoint)||(h.Platform=="ios"&&net.ParseIP(h.Endpoint)!=nil))||h.Network.Key()=="")){return nil,errors.New("invalid mobile history entry")}}
    return doc.Entries,nil
}
func(r *Runtime)Remember(d Device,n Network,address string)error{
    if (address!=""&&(n.Key()==""||!(endpoint(address)||(d.Platform=="ios"&&net.ParseIP(address)!=nil))))||!d.Preferred().Verified||d.Preferred().State!="available"{return nil}
    if err:=store.SecureDir(r.Root);err!=nil{return err};dir:=filepath.Join(r.Root,"mobile");unlock,e:=historyLock(dir);if e!=nil{return e};defer unlock()
    rows,e:=r.LoadHistory();if e!=nil{return e};next:=[]History{{d.Preferred().Medium,d.ID,d.Name,d.Platform,n,address,time.Now().UTC()}}
    for _,h:=range rows{if h.ID==d.ID&&h.Platform==d.Platform&&h.Network.Key()==n.Key()&&h.Endpoint==address{continue};if len(next)<128{next=append(next,h)}}
    return writeHistory(dir,next)
}
func writeHistory(dir string,rows []History)error{
    data,e:=json.Marshal(historyFile{1,rows});if e!=nil{return e};f,e:=os.CreateTemp(dir,".history-*");if e!=nil{return e};defer os.Remove(f.Name())
    if _,e=f.Write(data);e==nil{e=f.Sync()};if ce:=f.Close();e==nil{e=ce};if e!=nil{return e};return os.Rename(f.Name(),filepath.Join(dir,"history.json"))
}
func(r *Runtime)Probe(ctx context.Context,address string)(bool,bool){
    host,_,_:=net.SplitHostPort(address);if host==""{if net.ParseIP(address)==nil{return false,false};host=address};pingOK:=false
    if tool,e:=r.Tool("ping");e==nil{p,cancel:=context.WithTimeout(ctx,300*time.Millisecond);_,e=r.Run(p,tool,"-n","-c","1",host);cancel();pingOK=e==nil}
    if !endpoint(address){return pingOK,false}
    d:=net.Dialer{Timeout:300*time.Millisecond};c,e:=d.DialContext(ctx,"tcp",address);if e==nil{c.Close()};return pingOK,e==nil
}
func(r *Runtime)HistoryHints(ctx context.Context)(int,error){
    ctx,cancel:=context.WithTimeout(ctx,time.Second);defer cancel();rows,e:=r.LoadHistory();if e!=nil{return 0,e};if len(rows)==0{return 0,nil};n:=r.Network(ctx);if n.Key()==""{return 0,nil}
    var wg sync.WaitGroup;var mu sync.Mutex;count:=0;slots:=make(chan struct{},4);seen:=map[string]bool{}
    for _,h:=range rows{if h.Network.Key()!=n.Key()||seen[h.Endpoint]||len(seen)>=8{continue};seen[h.Endpoint]=true;wg.Add(1)
        go func(address string){defer wg.Done();select{case slots<-struct{}{}:case <-ctx.Done():return};defer func(){<-slots}();ping,tcp:=r.Probe(ctx,address);if ping||tcp{mu.Lock();count++;mu.Unlock()}}(h.Endpoint)}
    wg.Wait();return count,nil
}
func(r *Runtime)MDNS(ctx context.Context)[]string{
    tool,e:=r.Tool("adb");if e!=nil{return nil};data,e:=r.Run(ctx,tool,"mdns","services");if e!=nil{return nil};var out []string
    for _,line:=range strings.Split(string(data),"\n"){f:=strings.Fields(line);if len(f)==3&&strings.TrimSuffix(f[1],".")=="_adb-tls-connect._tcp"&&endpoint(f[2]){out=append(out,f[2]);if len(out)==32{break}}};return out
}
func ValidEndpoint(v string)bool{return endpoint(v)}

// CoreDevice hostnames are hints from a verified device record. DNS alone never
// establishes device identity; pair rechecks the same CoreDevice identifier.
func(r *Runtime)WirelessAddress(ctx context.Context,d Device)string{
    for _,t:=range d.Transports{if t.State=="available"&&t.Medium=="wireless"&&t.Verified&&endpoint(t.Target){return t.Target}}
    if d.Platform!="ios"{return ""};wireless:=false;for _,t:=range d.Transports{if t.Medium=="wireless"&&t.State=="available"&&t.Verified{wireless=true}};if !wireless{return ""}
    for _,host:=range d.Hosts{ips,e:=net.DefaultResolver.LookupIPAddr(ctx,host);if e==nil{for _,ip:=range ips{if ip.IP.IsPrivate()&&!ip.IP.IsLoopback(){return ip.IP.String()}}}};return ""
}

func(r *Runtime)CaptureHistory(ctx context.Context,rows []Device)error{
    for _,d:=range rows{if d.Preferred().State=="available"&&d.Preferred().Verified{if e:=r.Remember(d,Network{},"");e!=nil{return e}}}
    var candidates []Device;for _,d:=range rows{for _,t:=range d.Transports{if t.Medium=="wireless"&&t.State=="available"&&t.Verified{candidates=append(candidates,d);break}}}
    if len(candidates)==0{return nil};n:=r.Network(ctx);if n.Key()==""{return nil}
    for _,d:=range candidates{if ctx.Err()!=nil{return ctx.Err()};address:=r.WirelessAddress(ctx,d);if address!=""{if e:=r.Remember(d,n,address);e!=nil{return e}}};return nil
}

// Listing must never wait indefinitely behind another process updating history.
func historyLock(dir string)(func(),error){
    if e:=store.SecureDir(dir);e!=nil{return nil,e}
    fd,e:=syscall.Open(filepath.Join(dir,"history.lock"),syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|unix.O_CLOEXEC,0600);if e!=nil{return nil,e}
    f:=os.NewFile(uintptr(fd),"history.lock");st,e:=f.Stat();if e!=nil{f.Close();return nil,e};owner,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||owner.Uid!=uint32(os.Getuid()){f.Close();return nil,errors.New("unsafe mobile history lock")}
    if e=syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{f.Close();return nil,errors.New("mobile history is busy; retry later")}
    return func(){syscall.Flock(fd,syscall.LOCK_UN);f.Close()},nil
}

// Historical entries are never evidence of current availability.
func(r *Runtime)WithHistory(rows []Device)([]Device,error){
    history,e:=r.LoadHistory();if e!=nil{return rows,e};seen:=map[string]bool{}
    for _,d:=range rows{seen[d.Key()]=true}
    for _,h:=range history{d:=Device{ID:h.ID,Name:Safe(h.Name),Platform:h.Platform};if seen[d.Key()]{continue};seen[d.Key()]=true
        medium:=h.Medium;if medium==""{medium="wireless"};d.Transports=[]Transport{{Target:h.Endpoint,Medium:medium,State:"offline",Verified:true}};rows=append(rows,d)
    };return rows,nil
}

// Forget removes Janus metadata only; native pairing and transports are untouched.
func(r *Runtime)Forget(id string)error{
    dir:=filepath.Join(r.Root,"mobile");unlock,e:=historyLock(dir);if e!=nil{return e};defer unlock()
    rows,e:=r.LoadHistory();if e!=nil{return e};kept:=[]History{};found:=false
    for _,h:=range rows{if (Device{ID:h.ID,Platform:h.Platform}).DisplayID()==id{found=true}else{kept=append(kept,h)}}
    if !found{return errors.New("mobile history no longer exists; refresh the device list")}
    return writeHistory(dir,kept)
}
