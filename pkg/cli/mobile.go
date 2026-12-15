package cli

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
func mobileSummaries(rows []mobile.Device,targets []sqlite.Target)[]janus.Device{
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
    if q!=""&&len(choices)==1{return choices[0],nil}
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
func connectMobile(cmd *cobra.Command,r *mobile.Runtime,d mobile.Device)error{
    if d.Platform=="ios"{return errors.New("interactive connections to iOS devices are not supported yet")}
    if d.Preferred().State=="unauthorized"{return errors.New("Android device is not authorized; unlock it and approve USB debugging, then retry")}
    verified,e:=r.Revalidate(cmd.Context(),d);if e!=nil{return e};tool,e:=r.Tool("adb");if e!=nil{return e}
    fmt.Fprintln(cmd.ErrOrStderr(),"Connecting via "+verified.Preferred().Medium+". A disconnected shell is not automatically resumed.")
    rememberMobile(cmd,r,verified)
    return mobileProcess(cmd.Context(),cmd,tool,"-s",verified.Preferred().Target,"shell")
}
func rememberMobile(cmd *cobra.Command,r *mobile.Runtime,d mobile.Device){
    ctx,cancel:=context.WithTimeout(cmd.Context(),time.Second);defer cancel()
    address:=r.WirelessAddress(ctx,d);if address==""{return};n:=r.Network(ctx)
    if e:=r.Remember(d,n,address);e!=nil{terminal.PrintWarningBlock(cmd.ErrOrStderr(),"wireless history could not be saved; connection is unaffected",nil,nil)}
}
// Shared connect selection uses opaque candidate indexes, never display IDs as keys.
func mobileConnectSelection(cmd *cobra.Command,s store.Store,r *mobile.Runtime,args []string,include bool,adapters []deviceConnectionAdapter)(bool,error){
    saved,e:=savedDevices(s);if e!=nil{return true,e}
    if !include&&len(args)==0{return false,nil}
    if !include&&len(args)>0{if _,e:=resolve(saved,args[0]);e==nil{return false,nil}}
    mobiles:=mobileDiscovery(cmd,r);type entry struct{saved *janus.Profile;mobile *mobile.Device};var entries []entry;var candidates []selector.Candidate
    q:="";if len(args)>0{q=args[0]}
    for i:=range saved{p:=&saved[i];if q!=""&&q!=p.ID&&q!=displayID(p.ID)&&!strings.EqualFold(q,p.Name){continue};entries=append(entries,entry{saved:p});candidates=append(candidates,selector.Candidate{Name:p.Name,Path:strconv.Itoa(len(entries)-1),Detail:displayID(p.ID)+" · "+p.DeviceType()})}
    for i:=range mobiles{d:=&mobiles[i];if q!=""&&!mobileMatch(*d,q){continue};entries=append(entries,entry{mobile:d});t:=d.Preferred();c:=selector.Candidate{Name:d.Name,Path:strconv.Itoa(len(entries)-1),Detail:d.DisplayID()+" · "+d.Platform+" · "+t.Medium+" · "+t.State};if d.Platform=="ios"{c.Disabled=true;c.Detail+=" · interactive connections not supported"}else if t.State!="available"{c.Disabled=true};candidates=append(candidates,c)}
    if len(entries)==0{return true,errors.New("no matching devices; run janus devices --mobile")}
    index:=0
    if q==""||len(entries)>1{picked,ok,e:=selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select device"},candidates);if e!=nil{return true,fmt.Errorf("device selection: %w; specify an unambiguous ID",e)};if !ok{return true,errors.New("device selection cancelled")};index,e=strconv.Atoi(picked.Path);if e!=nil||index<0||index>=len(entries){return true,errors.New("invalid device selection")}}
    selected:=entries[index];if selected.mobile!=nil{return true,connectMobile(cmd,r,*selected.mobile)}
    if selected.saved.IsSQLite(){return true,connectDevice(cmd,*selected.saved,adapters)}
    p,e:=s.Get(selected.saved.ID);if e!=nil{return true,e};return true,connectDevice(cmd,p,adapters)
}
func pairCommand(r *mobile.Runtime)*cobra.Command{
    var address,pairAddress,platform string
    cmd:=&cobra.Command{Use:"pair [ID|NAME]",Short:"Discover or restore a mobile device's wireless connection.",Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        if platform!=""&&platform!="android"&&platform!="ios"{return errors.New("--platform must be android or ios")}
        if address!=""&&!mobile.ValidEndpoint(address){return errors.New("--address requires a literal IP:port")};if pairAddress!=""&&!mobile.ValidEndpoint(pairAddress){return errors.New("--pair-address requires a literal IP:port")}
        ctx,cancel:=context.WithTimeout(cmd.Context(),60*time.Second);defer cancel()
        rows:=mobileDiscovery(cmd,r);if platform!="android"{if known,e:=r.KnownIOS(ctx);e==nil{for _,d:=range known{found:=false;for _,old:=range rows{if old.Key()==d.Key(){found=true}};if !found{rows=append(rows,d)}}}};history,e:=r.LoadHistory();if e!=nil{return e};n:=r.Network(ctx)
        q:="";if len(args)>0{q=args[0]}
        // Only the current network contributes automatic history candidates.
        for _,h:=range history{if (n.Key()==""||h.Network.Key()!=n.Key())&&(q==""||!mobileMatch(mobile.Device{ID:h.ID,Name:h.Name,Platform:h.Platform},q)){continue};found:=false;for _,d:=range rows{if d.ID==h.ID&&d.Platform==h.Platform{found=true}};if !found{rows=append(rows,mobile.Device{ID:h.ID,Name:h.Name,Platform:h.Platform,Transports:[]mobile.Transport{{Target:h.Endpoint,Medium:"wireless",State:"offline",Verified:h.Platform!="android"||!h.LastSuccess.IsZero()}}})}}
        filtered:=rows[:0];for _,d:=range rows{if platform==""||d.Platform==platform{filtered=append(filtered,d)}};rows=filtered
        var selected mobile.Device
        if !(q==""&&platform=="android"&&address!="")&&len(rows)>0{selected,e=chooseMobile(cmd,rows,q,"pair");if e!=nil{return e}}else if address==""{return errors.New("no wireless history on the current Wi-Fi; connect via USB first, or provide --address IP:PORT and --platform android")}
        if selected.Platform=="ios"{if pairAddress!=""||address!=""{return errors.New("iOS pairing uses the registered CoreDevice identity, not an ADB address")};for _,h:=range history{if h.Platform=="ios"&&h.ID==selected.ID&&n.Key()!=""&&h.Network.Key()==n.Key(){ping,_:=r.Probe(ctx,h.Endpoint);fmt.Fprintf(cmd.ErrOrStderr(),"Historical iOS address ping=%t; verifying CoreDevice identity.\n",ping);break}};data,e:=r.CoreJSON(ctx,"device","info","details","--device",selected.ID);if e!=nil{return errors.New("iOS wireless connection could not be restored; unlock the device and enable network connection in Xcode, or connect via USB")};_ = data;fresh,_:=r.Discover(ctx);for _,d:=range fresh{if d.Key()==selected.Key()&&d.Preferred().State=="available"{rememberMobile(cmd,r,d);fmt.Fprintln(cmd.OutOrStdout(),"iOS device is available; interactive connections are not supported.");return nil}};return errors.New("iOS device availability not confirmed; check Xcode device trust")}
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
    }}
    cmd.Flags().StringVar(&address,"address","","Explicit wireless connection IP:port")
    cmd.Flags().StringVar(&pairAddress,"pair-address","","Android initial pairing IP:port; asks for the code interactively")
    cmd.Flags().StringVar(&platform,"platform","","Limit discovery to android or ios")
    return cmd
}
func installCommand(r *mobile.Runtime)*cobra.Command{
    var target,device string
    cmd:=&cobra.Command{Use:"install",Short:"Install an app on a mobile device using Ferrie.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        if strings.TrimSpace(target)==""{return errors.New("--target requires an app file or HTTP(S) URL")}
        parsed,e:=url.Parse(target);remote:=e==nil&&(parsed.Scheme=="https"||parsed.Scheme=="http")
        if remote{if parsed.Host==""||parsed.User!=nil{return errors.New("invalid app download URL")}}else{target,e=filepath.Abs(target);if e!=nil{return errors.New("invalid app file")};st,e:=os.Stat(target);if e!=nil||!st.Mode().IsRegular(){return errors.New("app file is unavailable; specify an existing regular package file")}}
        kind:="";ext:=strings.ToLower(filepath.Ext(target));if remote{ext=strings.ToLower(filepath.Ext(parsed.Path))};switch ext{case ".ipa":kind="ios";case ".apk",".apks",".aab":kind="android"};if !remote&&kind==""{return errors.New("unsupported app package; use APK, APKS, AAB or IPA")}
        rows:=mobileDiscovery(cmd,r);eligible:=[]mobile.Device{};for _,d:=range rows{if (kind==""||kind==d.Platform)&&d.Preferred().State=="available"{eligible=append(eligible,d)}}
        selected,e:=chooseMobile(cmd,eligible,device,"install");if e!=nil{return e}
        binary,e:=ensureFerrie(cmd.Context(),r);if e!=nil{return e}
        check,cancel:=context.WithTimeout(cmd.Context(),2*time.Second);help,e:=r.Run(check,binary,"--help");cancel();if e!=nil||!strings.Contains(string(help),"--target")||!strings.Contains(string(help),"--device"){return errors.New("Ferrie does not expose the required installation options; update Ferrie")}
        selected,e=r.Revalidate(cmd.Context(),selected);if e!=nil{return e}
        fmt.Fprintln(cmd.ErrOrStderr(),"Installing through Ferrie. Dependency and destructive-reinstall confirmations remain interactive.")
        if e=mobileProcess(cmd.Context(),cmd,binary,"--target",target,"--device",selected.Preferred().Target,"--"+selected.Platform);e!=nil{return errors.New("Ferrie installation did not complete; inspect its reported stage before retrying")}
        fmt.Fprintln(cmd.OutOrStdout(),"Installation completed.");return nil
    }}
    cmd.Flags().StringVar(&target,"target","","App package file or HTTP(S) download URL")
    cmd.Flags().StringVar(&device,"device","","Exact mobile device ID or unique name")
    return cmd
}


func mobileHistoryProfiles(r *mobile.Runtime)([]janus.Profile,error){
    rows,e:=r.WithHistory(nil);if e!=nil{return nil,e};profiles:=[]janus.Profile{}
    for _,d:=range rows{profiles=append(profiles,janus.Profile{ID:d.DisplayID(),Name:d.Name,Platform:d.Platform,Type:d.Preferred().Medium})}
    return profiles,nil
}

func ensureFerrie(ctx context.Context,r *mobile.Runtime)(string,error){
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
