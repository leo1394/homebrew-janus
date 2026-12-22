package mobilecli

import (
    "context"
    "errors"
    "fmt"
    "net/url"
    "os"
    "os/exec"
    "os/signal"
    "syscall"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    sqlite "github.com/leo1394/homebrew-janus/internal/mobilesqlite"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/leo1394/homebrew-janus/pkg/janus"
    "github.com/spf13/cobra"
    "golang.org/x/term"
)

func mobileDiscovery(cmd *cobra.Command,r *mobile.Runtime)[]mobile.Device{
    ctx,cancel:=context.WithTimeout(cmd.Context(),3*time.Second);defer cancel()
    rows,warnings:=r.Discover(ctx);for _,warning:=range warnings{terminal.PrintWarningBlock(cmd.ErrOrStderr(),warning,nil,nil)};if e:=r.CaptureHistory(ctx,rows);e!=nil{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"wireless history was not updated",nil,nil)};return rows
}
func mobileSummary(d mobile.Device)janus.Device{
    t:=d.Preferred();connected:=t.State=="available"||t.State=="unauthorized";ready:=t.State=="available";medium:=t.Medium;if medium=="unknown"{medium="—"}
    return janus.Device{ID:d.DisplayID(),Name:d.Name,Platform:d.Platform,Type:medium,Connected:&connected,Ready:&ready}
}
func MobileSummaries(rows []mobile.Device,targets []sqlite.Target)[]janus.Device{
    result:=make([]janus.Device,0,len(rows)+len(targets))
    phones:=make(map[string]janus.Device,len(rows))
    for _,d:=range rows{
        phone:=mobileSummary(d)
        phones[phone.ID]=phone
        result=append(result,phone)
    }
    for _,t:=range targets{
        // Use the merged phone status, leaving both values unknown if absent.
        phone:=phones[t.Mobile]
        p:=t.Profile()
        result=append(result,janus.Device{ID:displayID(p.ID),Name:p.Name,Platform:p.Platform,Type:p.Type,Connected:phone.Connected,Ready:phone.Ready})
    }
    return result
}
func mobileMatch(d mobile.Device,q string)bool{return d.DisplayID()==q||d.ID==q||strings.EqualFold(d.Name,q)}
func chooseMobile(cmd *cobra.Command,rows []mobile.Device,q string,purpose string)(mobile.Device,error){
    var choices []mobile.Device;for _,d:=range rows{if q==""||mobileMatch(d,q){choices=append(choices,d)}}
    if len(choices)==0{return mobile.Device{},errors.New("no matching mobile devices; run janus devices --mobile or janus pair")}
    if q!=""{
        for _,d:=range choices{if d.DisplayID()==q{return d,nil}}
        if len(choices)==1{return choices[0],nil}
        return mobile.Device{},errors.New("AMBIGUOUS_TARGET: specify device ID")
    }
    var candidates []selector.Candidate
    for i,d:=range choices{t:=d.Preferred();c:=selector.Candidate{Name:d.Name,Path:strconv.Itoa(i),Detail:d.DisplayID()+" · "+d.Platform+" · "+t.Medium+" · "+t.State};if purpose=="sqlite"&&(!t.Verified||t.State!="available"){c.Disabled=true};if purpose=="connect"&&(d.Platform=="ios"||t.State!="available"){c.Disabled=true;if d.Platform=="ios"{c.Detail+=" · interactive connections not supported"}};candidates=append(candidates,c)}
    picked,ok,e:=selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select mobile device"},candidates);if e!=nil{return mobile.Device{},fmt.Errorf("mobile device selection: %w; specify an unambiguous ID",e)};if !ok{return mobile.Device{},errors.New("device selection cancelled")}
    i,e:=strconv.Atoi(picked.Path);if e!=nil||i<0||i>=len(choices){return mobile.Device{},errors.New("invalid mobile selection")};return choices[i],nil
}
func mobileProcess(ctx context.Context,cmd *cobra.Command,path string,args ...string)error{
    ctx,cancel:=signal.NotifyContext(ctx,os.Interrupt,syscall.SIGTERM);defer cancel()
    child:=exec.CommandContext(ctx,path,args...);child.Cancel=func()error{if child.Process!=nil{return child.Process.Signal(os.Interrupt)};return nil};child.Stdin=cmd.InOrStdin();child.Stdout=cmd.OutOrStdout();child.Stderr=cmd.ErrOrStderr();child.WaitDelay=2*time.Second
    // ADB owns its local terminal mode while running. Restore the parent state
    // even if the child exits abnormally; do not reset unrelated global modes.
    if f,ok:=child.Stdin.(*os.File);ok&&term.IsTerminal(int(f.Fd())){if state,e:=term.GetState(int(f.Fd()));e==nil{defer term.Restore(int(f.Fd()),state)}}
    return child.Run()
}
func ConnectMobile(cmd *cobra.Command,r *mobile.Runtime,d mobile.Device)error{
    if d.Platform=="ios"{return errors.New("interactive connections to iOS devices are not supported yet")}
    if d.Preferred().State=="unauthorized"{return errors.New("Android device is not authorized; unlock it and approve USB debugging, then retry")}
    verified,e:=r.Revalidate(cmd.Context(),d);if e!=nil{return e};tool,e:=r.Tool("adb");if e!=nil{return e}
    fmt.Fprintln(cmd.ErrOrStderr(),"Connecting via "+verified.Preferred().Medium+". A disconnected shell is not automatically resumed.")
    rememberMobile(cmd,r,verified)
    in,inOK:=cmd.InOrStdin().(*os.File)
    out,outOK:=cmd.OutOrStdout().(*os.File)
    interactive:=inOK&&outOK&&term.IsTerminal(int(in.Fd()))&&term.IsTerminal(int(out.Fd()))
    return mobileProcess(cmd.Context(),cmd,tool,shellArgs(verified.Preferred().Target,interactive)...)
}

func shellArgs(target string,interactive bool)[]string{
    args:=[]string{"-s",target,"shell"}
    // A bare exit inherits the last command's status. Let adb suppress
    // remote exit codes only for a terminal, never suppress adb's own errors.
    if interactive{args=append(args,"-x")}
    return args
}
func rememberMobile(cmd *cobra.Command,r *mobile.Runtime,d mobile.Device){
    ctx,cancel:=context.WithTimeout(cmd.Context(),time.Second);defer cancel()
    address:=r.WirelessAddress(ctx,d);if address==""{return};n:=r.Network(ctx)
    if e:=r.Remember(d,n,address);e!=nil{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"wireless history could not be saved; connection is unaffected",nil,nil)}
}
func iosPairSuccess(d mobile.Device)string{
    medium:="Unknown"
    switch d.Preferred().Medium{case "wireless":medium="Wireless";case "usb":medium="USB"}
    return fmt.Sprintf("✓ iOS device connected successfully.\n  Device: %s\n  Transport: %s",d.Name,medium)
}
func pair(cmd *cobra.Command,r *mobile.Runtime,c mobileapi.Call)error{
    address,pairAddress,platform:=c.Address,c.PairAddress,c.Platform
    if platform!=""&&platform!="android"&&platform!="ios"{return errors.New("--platform must be android or ios")}
    if address!=""&&!mobile.ValidEndpoint(address){return errors.New("--address requires a literal IP:port")};if pairAddress!=""&&!mobile.ValidEndpoint(pairAddress){return errors.New("--pair-address requires a literal IP:port")}
    ctx,cancel:=context.WithTimeout(cmd.Context(),60*time.Second);defer cancel()
    rows:=mobileDiscovery(cmd,r);if platform!="android"{if known,e:=r.KnownIOS(ctx);e==nil{for _,d:=range known{found:=false;for _,old:=range rows{if old.Key()==d.Key(){found=true}};if !found{rows=append(rows,d)}}}};history,e:=r.LoadHistory();if e!=nil{return e};n:=r.Network(ctx)
    q:=c.ID
    // Only the current network contributes automatic history candidates.
    for _,h:=range history{if (n.Key()==""||h.Network.Key()!=n.Key())&&(q==""||!mobileMatch(mobile.Device{ID:h.ID,Name:h.Name,Platform:h.Platform},q)){continue};found:=false;for _,d:=range rows{if d.ID==h.ID&&d.Platform==h.Platform{found=true}};if !found{rows=append(rows,mobile.Device{ID:h.ID,Name:h.Name,Platform:h.Platform,Transports:[]mobile.Transport{{Target:h.Endpoint,Medium:"wireless",State:"offline",Verified:h.Platform!="android"||!h.LastSuccess.IsZero()}}})}}
    filtered:=rows[:0];for _,d:=range rows{if platform==""||d.Platform==platform{filtered=append(filtered,d)}};rows=filtered
    var selected mobile.Device
    if !(q==""&&platform=="android"&&address!="")&&len(rows)>0{selected,e=chooseMobile(cmd,rows,q,"pair");if e!=nil{return e}}else if address==""{return errors.New("no wireless history on the current Wi-Fi; connect via USB first, or provide --address IP:PORT and --platform android")}
    if selected.Platform=="ios"{if pairAddress!=""||address!=""{return errors.New("iOS pairing uses the registered CoreDevice identity, not an ADB address")};for _,h:=range history{if h.Platform=="ios"&&h.ID==selected.ID&&n.Key()!=""&&h.Network.Key()==n.Key(){ping,_:=r.Probe(ctx,h.Endpoint);fmt.Fprintf(cmd.ErrOrStderr(),"Historical iOS address ping=%t; verifying CoreDevice identity.\n",ping);break}};data,e:=r.CoreJSON(ctx,"device","info","details","--device",selected.ID);if e!=nil{return errors.New("iOS wireless connection could not be restored; unlock the device and enable network connection in Xcode, or connect via USB")};_ = data;fresh,_:=r.Discover(ctx);for _,d:=range fresh{if d.Key()==selected.Key()&&d.Preferred().State=="available"{rememberMobile(cmd,r,d);fmt.Fprintln(cmd.OutOrStdout(),iosPairSuccess(d));return nil}};return errors.New("iOS device availability not confirmed; check Xcode device trust")}
    if selected.Platform==""&&(platform!="android"||address==""||q!=""){return errors.New("new wireless pairing requires --platform android --address IP:PORT without an unverified device ID")}
    tool,e:=r.Tool("adb");if e!=nil{return e}
    if pairAddress!=""{fmt.Fprintln(cmd.ErrOrStderr(),"Complete Android pairing using the device's pairing code. The connection port may differ.");if e=mobileProcess(ctx,cmd,tool,"pair",pairAddress);e!=nil{return errors.New("Android pairing did not complete; check the pairing port and device prompt")}}
    endpoints:=[]string{};if address!=""{endpoints=append(endpoints,address)}else{
        for _,h:=range history{if h.Endpoint!=""&&h.ID==selected.ID&&h.Platform=="android"&&n.Key()!=""&&h.Network.Key()==n.Key(){endpoints=append(endpoints,h.Endpoint);if len(endpoints)==8{break}}}
        if len(endpoints)==0{for _,t:=range selected.Transports{if t.Medium=="wireless"&&mobile.ValidEndpoint(t.Target){endpoints=append(endpoints,t.Target)}}}
    }
    if len(endpoints)==0{found:=r.MDNS(ctx);if len(found)==0{return errors.New("no wireless endpoint found; enable wireless debugging and use --address with the connection IP:port")};choices:=[]selector.Candidate{};for _,v:=range found{choices=append(choices,selector.Candidate{Name:v,Path:v,Detail:"ADB discovered connection endpoint; identity will be verified"})};picked,ok,e:=selector.SelectOne(ctx,os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select wireless endpoint"},choices);if e!=nil{return e};if !ok{return errors.New("device selection cancelled")};endpoints=append(endpoints,picked.Path)}
    reachable:=[]string{}
    for _,endpoint:=range endpoints{ping,tcp:=r.Probe(ctx,endpoint);fmt.Fprintf(cmd.ErrOrStderr(),"Network probe: ping=%t, protocol port=%t (not an identity check)\n",ping,tcp);if tcp{reachable=append(reachable,endpoint)}}
    if len(reachable)==0&&address==""{
        found:=r.MDNS(ctx);choices:=[]selector.Candidate{}
        for _,v:=range found{choices=append(choices,selector.Candidate{Name:v,Path:v,Detail:"Current ADB service; historical address unavailable"})}
        if len(choices)>0{picked,ok,e:=selector.SelectOne(ctx,os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select rediscovered wireless endpoint"},choices);if e!=nil{return e};if !ok{return errors.New("device selection cancelled")};_,tcp:=r.Probe(ctx,picked.Path);if tcp{reachable=append(reachable,picked.Path)}}
    }
    for _,endpoint:=range reachable{
        output,e:=r.Run(ctx,tool,"connect",endpoint);if e!=nil||(!strings.Contains(string(output),"connected to ")&&!strings.Contains(string(output),"already connected to ")){continue}
        fresh,_:=r.Discover(ctx)
        for _,d:=range fresh{for _,t:=range d.Transports{if t.Target!=endpoint||t.State!="available"||!t.Verified{continue};if selected.ID!=""&&d.Key()!=selected.Key(){return errors.New("wireless device identity changed; history was not overwritten")};d.Transports=[]mobile.Transport{t};if e=r.Remember(d,n,endpoint);e!=nil{return e};fmt.Fprintln(cmd.OutOrStdout(),"Wireless device connected and identity verified.");if n.Key()==""{fmt.Fprintln(cmd.ErrOrStderr(),"Wi-Fi identity unavailable; connection history was not saved.")};return nil}}
        return errors.New("wireless endpoint connected but device identity could not be verified; history was not saved")
    }
    return errors.New("wireless endpoints are unavailable; check the current Wi-Fi and wireless debugging connection port")
}
func install(cmd *cobra.Command,r *mobile.Runtime,c mobileapi.Call)error{
    target,device:=c.Target,c.ID
    if strings.TrimSpace(target)==""{return errors.New("--target requires an app file or HTTP(S) URL")}
    parsed,e:=url.Parse(target);remote:=e==nil&&(parsed.Scheme=="https"||parsed.Scheme=="http")
    if remote{if parsed.Host==""||parsed.User!=nil{return errors.New("invalid app download URL")}}else{target,e=filepath.Abs(target);if e!=nil{return errors.New("invalid app file")};st,e:=os.Stat(target);if e!=nil||!st.Mode().IsRegular(){return errors.New("app file is unavailable; specify an existing regular package file")}}
    kind:="";ext:=strings.ToLower(filepath.Ext(target));if remote{ext=strings.ToLower(filepath.Ext(parsed.Path))};switch ext{case ".ipa":kind="ios";case ".apk",".apks",".aab":kind="android"};if !remote&&kind==""{return errors.New("unsupported app package; use APK, APKS, AAB or IPA")}
    rows:=mobileDiscovery(cmd,r);eligible:=[]mobile.Device{};for _,d:=range rows{if (kind==""||kind==d.Platform)&&d.Preferred().State=="available"{eligible=append(eligible,d)}}
    selected,e:=chooseMobile(cmd,eligible,device,"install");if e!=nil{return e}
    binary,e:=EnsureFerrie(cmd.Context(),r);if e!=nil{return e}
    check,cancel:=context.WithTimeout(cmd.Context(),2*time.Second);help,e:=r.Run(check,binary,"--help");cancel();if e!=nil||!strings.Contains(string(help),"--target")||!strings.Contains(string(help),"--device"){return errors.New("Ferrie does not expose the required installation options; update Ferrie")}
    selected,e=r.Revalidate(cmd.Context(),selected);if e!=nil{return e}
    fmt.Fprintln(cmd.ErrOrStderr(),"Installing through Ferrie. Dependency and destructive-reinstall confirmations remain interactive.")
    if e=mobileProcess(cmd.Context(),cmd,binary,"--target",target,"--device",selected.Preferred().Target,"--"+selected.Platform);e!=nil{return errors.New("Ferrie installation did not complete; inspect its reported stage before retrying")}
    fmt.Fprintln(cmd.OutOrStdout(),"Installation completed.");return nil
}


func EnsureFerrie(ctx context.Context,r *mobile.Runtime)(string,error){
    if binary,e:=r.Tool("ferrie");e==nil{return binary,nil}
    brew,e:=r.Tool("brew");if e!=nil{return "",errors.New("Ferrie is missing and Homebrew was not found; install Homebrew, then retry janus install")}
    install,cancel:=context.WithTimeout(ctx,5*time.Minute);defer cancel()
    if _,e=r.Run(install,brew,"install","--quiet","leo1394/ferrie/ferrie");e!=nil{
        if ctx.Err()!=nil{return "",ctx.Err()}
        if install.Err()!=nil{return "",errors.New("Ferrie dependency installation timed out; check Homebrew state with brew list ferrie before retrying")}
        return "",fmt.Errorf("Ferrie dependency installation failed: %w; run brew install leo1394/ferrie/ferrie to inspect Homebrew diagnostics",e)
    }
    if binary,e:=r.Tool("ferrie");e==nil{return binary,nil}
    prefix,e:=r.Run(install,brew,"--prefix","leo1394/ferrie/ferrie");if e!=nil{return "",errors.New("Ferrie installation finished but its location could not be resolved; run brew --prefix leo1394/ferrie/ferrie")}
    location:=strings.TrimSpace(string(prefix));if !filepath.IsAbs(location)||strings.ContainsAny(location,"\r\n\x00"){return "",errors.New("Homebrew returned an invalid Ferrie installation path")}
    binary:=filepath.Join(location,"bin","ferrie");info,e:=os.Stat(binary);if e!=nil||!info.Mode().IsRegular()||info.Mode()&0111==0{return "",errors.New("Ferrie executable is unavailable after dependency installation; run brew reinstall leo1394/ferrie/ferrie")}
    return binary,nil
}

func displayID(id string)string{return strings.TrimPrefix(id,"database:")}

type Runner struct{Runtime *mobile.Runtime}
func New(r *mobile.Runtime)Runner{return Runner{r}}
func (r Runner) Run(cmd *cobra.Command,c mobileapi.Call)([]janus.Device,error){
    mobileRuntime:=r.Runtime
    s:=store.Store{Root:mobileRuntime.Root}
    switch c.Method{
    case "device.list":
        targets,err:=sqlite.List(s);if err!=nil{return nil,err}
        mobileCtx,mobileCancel:=context.WithTimeout(cmd.Context(),3*time.Second);defer mobileCancel()
        mobileRows,warnings:=mobileRuntime.Discover(mobileCtx)
        mobileRuntime.CollectSystems(mobileCtx,mobileRows)
        for _,warning:=range warnings{terminal.PrintWarningBlock(cmd.ErrOrStderr(),warning,nil,nil)}
        if e:=mobileRuntime.CaptureHistory(mobileCtx,mobileRows);e!=nil{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"wireless history was not updated; discovered devices remain available",nil,nil)}
        if merged,e:=mobileRuntime.WithHistory(mobileRows);e==nil{mobileRows=merged}else{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"mobile device history unavailable",nil,nil)}
        result:=MobileSummaries(mobileRows,targets)
        if count,e:=mobileRuntime.HistoryHints(mobileCtx);e!=nil{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"mobile history unavailable; current discovery is unaffected",nil,nil)}else if count>0{fmt.Fprintf(cmd.ErrOrStderr(),"%d historical wireless endpoints responded; run janus pair to verify and restore a connection.\n",count)}
        return result,nil
    case "device.pair":return nil,pair(cmd,mobileRuntime,c)
    case "device.install":return nil,install(cmd,mobileRuntime,c)
    case "device.connect":
        d,e:=chooseMobile(cmd,mobileDiscovery(cmd,mobileRuntime),c.ID,"connect");if e!=nil{return nil,e}
        return nil,ConnectMobile(cmd,mobileRuntime,d)
    case "device.profile":
        history,e:=mobileRuntime.LoadHistory();if e!=nil{return nil,e}
        phones:=map[string]mobile.History{}
        for _,h:=range history{
            id:=(mobile.Device{Platform:h.Platform,ID:h.ID}).DisplayID()
            if old,ok:=phones[id];!ok||h.LastSuccess.After(old.LastSuccess){phones[id]=h}
        }
        p:=janus.Profile{ID:c.ID}
        if h,ok:=phones[c.ID];ok{return nil,showMobileProfile(cmd,mobileRuntime,p,h,c.Refresh,c.JSON)}
        return nil,SQLiteProfile(cmd,s,mobileRuntime,p,phones,c.Refresh,c.JSON)
    case "device.remove":
        if strings.HasPrefix(c.ID,"database:"){return nil,sqlite.Revoke(s,c.ID,true)}
        return nil,mobileRuntime.Forget(c.ID)
    case "device.rename":return nil,sqlite.Rename(s,c.ID,c.Name)
    case "sqlite.close":return nil,sqlite.Revoke(s,c.ID,false)
    case "sqlite.open":
        t,e:=sqlite.Get(s,c.ID);if e!=nil{return nil,e}
        return nil,runSQLite(cmd,s,mobileRuntime,t,false)
    case "sqlite.spawn":
        t:=sqlite.Target{App:c.App,Database:c.Database,Mode:c.Mode,Locked:c.Readonly,Mobile:c.ID}
        return nil,runSQLite(cmd,s,mobileRuntime,t,false)
    }
    return nil,errors.New("unsupported mobile method")
}
