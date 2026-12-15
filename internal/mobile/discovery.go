// Package mobile keeps discovered devices separate from saved credential profiles.
package mobile

import (
    "bytes"
    "context"
    "crypto/sha1"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "sort"
    "strings"
    "sync"
    "unicode"
    "time"
)

type Transport struct {
    Target string `json:"target"`
    Medium string `json:"medium"`
    State string `json:"state"`
    Verified bool `json:"verified"`
}
type Device struct {
    ID string `json:"id"`
    Name string `json:"name"`
    Platform string `json:"platform"`
    Transports []Transport `json:"transports"`
    Hosts []string `json:"-"`
    System SystemInfo `json:"-"`
}
// DisplayID is a deterministic UUIDv5; protocol identifiers remain internal.
func (d Device) DisplayID()string{
    namespace:=[]byte{0x6b,0xa7,0xb8,0x11,0x9d,0xad,0x11,0xd1,0x80,0xb4,0x00,0xc0,0x4f,0xd4,0x30,0xc8}
    hash:=sha1.New();hash.Write(namespace);hash.Write([]byte("janus:mobile:"+d.Key()));id:=hash.Sum(nil)[:16];id[6]=(id[6]&0x0f)|0x50;id[8]=(id[8]&0x3f)|0x80
    return fmt.Sprintf("%x-%x-%x-%x-%x",id[:4],id[4:6],id[6:8],id[8:10],id[10:])
}
func (d Device) Key()string{return d.Platform+"\x00"+d.ID}
func (d Device) Preferred()Transport{
    best:=Transport{Medium:"unknown",State:"unavailable"};score:=-1
    for _,t:=range d.Transports{s:=0;if t.State=="available"{s+=10};if t.Medium=="usb"{s+=2}else if t.Medium=="wireless"{s++};if s>score{best=t;score=s}}
    return best
}
type Runner func(context.Context,string,...string)([]byte,error)
type Runtime struct { Root string; Lookup func(string)(string,error); Run Runner }
func New(root string)*Runtime{return &Runtime{Root:root,Lookup:exec.LookPath,Run:run}}
type boundedBuffer struct{bytes.Buffer}
func(b *boundedBuffer)Write(p []byte)(int,error){if b.Len()+len(p)>1024*1024{return 0,errors.New("mobile tool output exceeds limit")};return b.Buffer.Write(p)}
func run(ctx context.Context,path string,args ...string)([]byte,error){
    var out,stderr boundedBuffer;c:=exec.CommandContext(ctx,path,args...);c.Stdout=&out;c.Stderr=&stderr;c.WaitDelay=time.Second
    if err:=c.Run();err!=nil{if ctx.Err()!=nil{return nil,ctx.Err()};return nil,fmt.Errorf("tool failed: %w",err)};return out.Bytes(),nil
}
func Safe(value string)string{return strings.Map(func(r rune)rune{if unicode.IsControl(r)||unicode.In(r,unicode.Cf){return -1};return r},value)}
func validID(v string)bool{return v!=""&&len(v)<=256&&!strings.HasPrefix(v,"-")&&Safe(v)==v&&!strings.ContainsAny(v," \t\n\r")}
func stable(v string)bool{switch strings.ToLower(v){case "","unknown","null","none","0123456789abcdef","0000000000000000":return false};return validID(v)}
func(r *Runtime)Tool(name string)(string,error){
    p,e:=r.Lookup(name);if e==nil&&filepath.IsAbs(p){return p,nil}
    if name=="adb"{for _,key:=range []string{"ANDROID_SDK_ROOT","ANDROID_HOME"}{if root:=os.Getenv(key);filepath.IsAbs(root){p=filepath.Join(root,"platform-tools","adb");if st,err:=os.Stat(p);err==nil&&st.Mode().IsRegular()&&st.Mode()&0111!=0{return p,nil}}}}
    return "",fmt.Errorf("%s is unavailable; install or configure the required tool",name)
}
func ParseADB(data []byte)([]Device,error){
    if len(data)>1024*1024{return nil,errors.New("ADB output exceeds limit")}
    if !strings.Contains(string(data),"List of devices attached"){return nil,errors.New("unrecognized ADB discovery output")}
    var rows []Device
    for _,line:=range strings.Split(string(data),"\n"){
        f:=strings.Fields(line);if len(f)<2||strings.HasPrefix(line,"List of devices")||strings.HasPrefix(f[0],"*"){continue}
        if strings.HasPrefix(f[0],"emulator-"){continue};if !validID(f[0]){return nil,errors.New("invalid ADB target")}
        state:=f[1];if state=="device"{state="available"};medium:="unknown";name:=f[0]
        if _,_,err:=net.SplitHostPort(f[0]);err==nil||strings.Contains(f[0],"._adb-tls-connect._tcp"){medium="wireless"}
        for _,v:=range f[2:]{if strings.HasPrefix(v,"usb:"){medium="usb"};if strings.HasPrefix(v,"model:"){name=strings.ReplaceAll(strings.TrimPrefix(v,"model:"),"_"," ")}}
        rows=append(rows,Device{ID:f[0],Name:Safe(name),Platform:"android",Transports:[]Transport{{Target:f[0],Medium:medium,State:state}}})
        if len(rows)>128{return nil,errors.New("too many ADB devices")}
    };return rows,nil
}
func(r *Runtime)android(ctx context.Context)([]Device,error){
    path,err:=r.Tool("adb");if err!=nil{return nil,nil}
    data,err:=r.Run(ctx,path,"devices","-l");if err!=nil{return nil,err};rows,err:=ParseADB(data);if err!=nil{return nil,err}
    var wg sync.WaitGroup;slots:=make(chan struct{},4)
    for i:=range rows{wg.Add(1);go func(i int){defer wg.Done();select{case slots<-struct{}{}:case <-ctx.Done():return};defer func(){<-slots}()
        t:=&rows[i].Transports[0];if t.State!="available"{return}
        probe,cancel:=context.WithTimeout(ctx,700*time.Millisecond);defer cancel()
        data,err:=r.Run(probe,path,"-s",t.Target,"shell","getprop","ro.serialno");if err!=nil{return};id:=strings.TrimSpace(string(data));if !stable(id){return}
        rows[i].ID=id;t.Verified=true
    }(i)};wg.Wait();return rows,nil
}
type coreHardware struct{UDID,Platform,Reality,MarketingName,ProductType string}
type coreState struct{Name,OSVersionNumber,OSBuildUpdate string}
type coreConnection struct{PairingState,TunnelState,State,TransportType string;PotentialHostnames []string}
type coreInfo struct{
    Hardware coreHardware `json:"hardwareProperties"`
    Connection coreConnection `json:"connectionProperties"`
    Device coreState `json:"deviceProperties"`
    Properties struct{Hardware coreHardware;Connection coreConnection;State coreState}
}
func ParseCore(data []byte)([]Device,error){return parseCore(data,false)}
func parseCore(data []byte,includePaired bool)([]Device,error){
    var p struct{Info struct{Outcome string};Result struct{Devices *[]coreInfo}}
    if len(data)>1024*1024{return nil,errors.New("CoreDevice output exceeds limit")};if err:=json.Unmarshal(data,&p);err!=nil{return nil,errors.New("invalid CoreDevice JSON")}
    if p.Info.Outcome!="success"||p.Result.Devices==nil{return nil,errors.New("unsupported CoreDevice schema or discovery failed")}
    var rows []Device
    for _,v:=range *p.Result.Devices{
        h,c,n:=v.Hardware,v.Connection,v.Device.Name;if v.Properties.Hardware.UDID!=""{h=v.Properties.Hardware};if v.Properties.Connection.PairingState!=""{c=v.Properties.Connection};if v.Properties.State.Name!=""{n=v.Properties.State.Name}
        if h.Reality!="physical"||!strings.EqualFold(h.Platform,"iOS")||!validID(h.UDID){continue}
        connected:=c.State=="connected"||c.TunnelState=="connected"
        if !connected&&(!includePaired||c.PairingState!="paired"){continue}
        medium:="unknown";switch strings.ToLower(c.TransportType){case "wired","usb":medium="usb";case "localnetwork","network","wireless","wifi":medium="wireless"}
        state:="unavailable";if c.PairingState=="paired"&&connected{state="available"};if n==""{n=h.UDID}
        hosts:=[]string{};for _,host:=range c.PotentialHostnames{host=strings.TrimSuffix(host,".");if validID(host)&&strings.HasSuffix(host,".local")&&len(hosts)<3{hosts=append(hosts,host)}}
        version,build:=v.Device.OSVersionNumber,v.Device.OSBuildUpdate
        if version==""{version=v.Properties.State.OSVersionNumber}
        if build==""{build=v.Properties.State.OSBuildUpdate}
        system:=SystemInfo{OSVersion:version,BuildNumber:build,Make:"Apple",Model:h.MarketingName,ProductType:h.ProductType}
        rows=append(rows,Device{ID:h.UDID,Name:Safe(n),Platform:"ios",Transports:[]Transport{{h.UDID,medium,state,true}},Hosts:hosts,System:system.Clean()});if len(rows)>128{return nil,errors.New("too many iOS devices")}
    };return rows,nil
}
func(r *Runtime)CoreJSON(ctx context.Context,args ...string)([]byte,error){
    tool,err:=r.Tool("xcrun");if err!=nil{return nil,err};dir,err:=os.MkdirTemp("","janus-coredevice-*");if err!=nil{return nil,err};defer os.RemoveAll(dir)
    path:=filepath.Join(dir,"result.json");argv:=append([]string{"devicectl"},args...);argv=append(argv,"--json-output",path,"--timeout","5")
    if _,err=r.Run(ctx,tool,argv...);err!=nil{return nil,err};f,err:=os.Open(path);if err!=nil{return nil,err};defer f.Close();data,err:=io.ReadAll(io.LimitReader(f,1024*1024+1));if len(data)>1024*1024{return nil,errors.New("CoreDevice output exceeds limit")};return data,err
}
func Merge(rows []Device)[]Device{
    result:=[]Device{};index:=map[string]int{}
    for _,d:=range rows{if len(d.Transports)==0{continue};key:=d.Key();if !d.Transports[0].Verified{key+="\x00"+d.Transports[0].Target}
        if i,ok:=index[key];ok{result[i].System=result[i].System.WithCache(d.System);for _,t:=range d.Transports{duplicate:=false;for _,old:=range result[i].Transports{if t==old{duplicate=true}};if !duplicate{result[i].Transports=append(result[i].Transports,t)}}}else{index[key]=len(result);result=append(result,d)}}
    sort.SliceStable(result,func(i,j int)bool{if result[i].Platform!=result[j].Platform{return result[i].Platform<result[j].Platform};return result[i].ID<result[j].ID});return result
}
func(r *Runtime)Discover(ctx context.Context)([]Device,[]string){
    ctx,cancel:=context.WithTimeout(ctx,3*time.Second);defer cancel()
    type reply struct{rows []Device;err error;kind string};ch:=make(chan reply,2)
    go func(){rows,e:=r.android(ctx);ch<-reply{rows,e,"Android"}}()
    go func(){if runtime.GOOS!="darwin"{ch<-reply{};return};if _,e:=r.Tool("xcrun");e!=nil{ch<-reply{};return};data,e:=r.CoreJSON(ctx,"list","devices");var rows []Device;if e==nil{rows,e=parseCore(data,true)};ch<-reply{rows,e,"iOS"}}()
    var rows []Device;var warnings []string
    for i:=0;i<2;i++{v:=<-ch;rows=append(rows,v.rows...);if v.err!=nil{warnings=append(warnings,discoveryWarning(v.kind,v.err))}}
    return Merge(rows),warnings
}
func(r *Runtime)Revalidate(ctx context.Context,want Device)(Device,error){
    rows,_:=r.Discover(ctx);for _,d:=range rows{if d.Key()==want.Key(){for _,t:=range d.Transports{if t.Target==want.Preferred().Target&&t.Medium==want.Preferred().Medium&&t.State=="available"&&(!want.Preferred().Verified||t.Verified){d.Transports=[]Transport{t};return d,nil}}}}
    return Device{},errors.New("mobile device or selected transport is no longer available; run janus devices --mobile")
}

func(r *Runtime)KnownIOS(ctx context.Context)([]Device,error){
    data,e:=r.CoreJSON(ctx,"list","devices");if e!=nil{return nil,e};rows,e:=parseCore(data,true);return Merge(rows),e
}

func discoveryWarning(kind string,err error)string{
    tool:="adb devices -l";if kind=="iOS"{tool="xcrun devicectl list devices"}
    if errors.Is(err,context.DeadlineExceeded){return kind+" discovery timed out within the mobile scan budget; run "+tool+" to check tool responsiveness"}
    if errors.Is(err,context.Canceled){return kind+" discovery canceled"}
    var exit *exec.ExitError
    if errors.As(err,&exit){return fmt.Sprintf("%s discovery command failed (exit %d); run %s for the tool's diagnostic",kind,exit.ExitCode(),tool)}
    switch err.Error(){case "invalid CoreDevice JSON","unsupported CoreDevice schema or discovery failed","unrecognized ADB discovery output":return kind+" discovery response was not recognized; check the installed tool version with "+tool}
    return kind+" discovery could not read the tool result; run "+tool+" to check the local development environment"
}
