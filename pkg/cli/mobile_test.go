package cli

import (
    "github.com/leo1394/homebrew-janus/internal/mobilecli"
    "bytes"
    "context"
    "errors"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestMobileListingIsOptIn(t *testing.T){
    for _,enabled:=range []bool{false,true}{
        s:=store.Store{Root:filepath.Join(t.TempDir(),"store")};m:=mobile.New(s.Root);calls:=0
        m.Lookup=func(name string)(string,error){if name=="adb"{return "/synthetic/adb",nil};return "",os.ErrNotExist}
        m.Run=func(_ context.Context,_ string,args ...string)([]byte,error){calls++;if args[0]=="devices"{return []byte("List of devices attached\nfixture unauthorized usb:1 model:Test_Phone\n"),nil};return nil,errors.New("unexpected probe")}
        root,e:=New(Options{Store:s,Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out,stderr bytes.Buffer;root.SetOut(&out);root.SetErr(&stderr);args:=[]string{"devices","--json"};if enabled{args=append(args,"--mobile")};root.SetArgs(args)
        if e=root.Execute();e!=nil{t.Fatal(e)}
        if enabled{if calls!=1||!strings.Contains(out.String(),(mobile.Device{ID:"fixture",Platform:"android"}).DisplayID())||!strings.Contains(out.String(),`"platform":"android"`)||!strings.Contains(out.String(),`"type":"usb"`){t.Fatal(calls,out.String())}}else if calls!=0||strings.Contains(out.String(),"android"){t.Fatal("default scanned mobile",calls,out.String())}
    }
}
func TestIOSConnectRejectedWithoutLaunchingTools(t *testing.T){
    m:=mobile.New(t.TempDir());m.Lookup=func(string)(string,error){t.Fatal("unexpected tool lookup");return "",nil}
    root,e:=New(Options{Store:store.Store{Root:t.TempDir()},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)}
    e=mobilecli.ConnectMobile(root,m,mobile.Device{ID:"phone",Platform:"ios"})
    if e==nil||!strings.Contains(e.Error(),"not supported"){t.Fatal(e)}
}
func TestMobileCommandsValidateBeforeDiscovery(t *testing.T){
    for _,args:=range [][]string{{"pair","--address","host:1234"},{"pair","--platform","other"},{"install"},{"install","--target","missing.apk"}}{
        m:=mobile.New(t.TempDir());m.Lookup=func(string)(string,error){t.Fatal("validation invoked tool",args);return "",nil}
        root,e:=New(Options{Store:store.Store{Root:t.TempDir()},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};root.SetArgs(args);root.SetOut(&bytes.Buffer{});root.SetErr(&bytes.Buffer{})
        if e=root.Execute();e==nil{t.Fatal("invalid input accepted",args)}
    }
}
func TestMobileHelpNoDiscovery(t *testing.T){
    for _,args:=range [][]string{{"devices","--help"},{"connect","--help"},{"pair","--help"},{"install","--help"}}{
        m:=mobile.New(t.TempDir());m.Lookup=func(string)(string,error){t.Fatal("help invoked tool");return "",nil}
        root,e:=New(Options{Store:store.Store{Root:t.TempDir()},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out bytes.Buffer;root.SetOut(&out);root.SetArgs(args);if e=root.Execute();e!=nil{t.Fatal(e)}
        if !strings.Contains(out.String(),"Usage:"){t.Fatal(out.String())}
    }
}

// A synthetic executable verifies the real subprocess argv without touching a device.
func TestMobileInstallLocksExactWirelessTarget(t *testing.T){
    dir:=t.TempDir();binary:=filepath.Join(dir,"ferrie");app:=filepath.Join(dir,"app.apk")
    if e:=os.WriteFile(binary,[]byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"),0700);e!=nil{t.Fatal(e)}
    if e:=os.WriteFile(app,[]byte("synthetic"),0600);e!=nil{t.Fatal(e)}
    m:=mobile.New(filepath.Join(dir,"store"));m.Lookup=func(name string)(string,error){switch name{case "ferrie":return binary,nil;case "adb":return "/synthetic/adb",nil};return "",os.ErrNotExist}
    m.Run=func(_ context.Context,path string,args ...string)([]byte,error){
        if path==binary{return []byte("--target --device --android --ios"),nil}
        if args[0]=="devices"{return []byte("List of devices attached\n192.0.2.4:41000 device model:Fixture\n"),nil}
        if args[0]=="-s"{return []byte("physical-serial\n"),nil};return nil,errors.New("unexpected command")
    }
    root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out,stderr bytes.Buffer;root.SetOut(&out);root.SetErr(&stderr);root.SetArgs([]string{"install","--target",app,"--device",(mobile.Device{ID:"physical-serial",Platform:"android"}).DisplayID()})
    if e=root.Execute();e!=nil{t.Fatal(e)}
    if !strings.Contains(out.String(),"--target\n"+app+"\n--device\n192.0.2.4:41000\n--android\n"){t.Fatal("incorrect target argv",out.String())}
}
func TestMobileConnectUsesSelectedTargetOnly(t *testing.T){
    dir:=t.TempDir();binary:=filepath.Join(dir,"adb")
    if e:=os.WriteFile(binary,[]byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"),0700);e!=nil{t.Fatal(e)}
    m:=mobile.New(filepath.Join(dir,"store"));m.Lookup=func(name string)(string,error){if name=="adb"{return binary,nil};return "",os.ErrNotExist}
    m.Run=func(_ context.Context,_ string,args ...string)([]byte,error){if args[0]=="devices"{return []byte("List of devices attached\nusb-target device usb:1 model:Fixture\n"),nil};return []byte("physical-serial\n"),nil}
    root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out bytes.Buffer;root.SetOut(&out);root.SetErr(&bytes.Buffer{});root.SetArgs([]string{"connect",(mobile.Device{ID:"physical-serial",Platform:"android"}).DisplayID()})
    if e=root.Execute();e!=nil{t.Fatal(e)};if out.String()!="-s\nusb-target\nshell\n"{t.Fatal(out.String())}
}

func TestMobileDiscoveryWarningReachesStderr(t *testing.T){
    m:=mobile.New(t.TempDir());m.Lookup=func(name string)(string,error){if name=="adb"{return "/fixture/adb",nil};return "",os.ErrNotExist}
    m.Run=func(context.Context,string,...string)([]byte,error){return nil,context.DeadlineExceeded}
    root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out,stderr bytes.Buffer;root.SetOut(&out);root.SetErr(&stderr);root.SetArgs([]string{"devices","--mobile","--json"})
    if e=root.Execute();e!=nil{t.Fatal(e)}
    if !strings.Contains(stderr.String(),"Warning: Android discovery timed out")||strings.Contains(out.String(),"Warning:"){t.Fatal("warning stream",stderr.String(),out.String())}
}

func TestRemoveMobileHistoryOnly(t *testing.T){
    m:=mobile.New(filepath.Join(t.TempDir(),"store"));m.Lookup=func(string)(string,error){t.Fatal("removal must not invoke device tools");return "",os.ErrNotExist}
    phone:=mobile.Device{ID:"native-phone",Name:"Test Phone",Platform:"android",Transports:[]mobile.Transport{{Target:"usb",Medium:"usb",State:"available",Verified:true}}}
    tablet:=mobile.Device{ID:"native-tablet",Name:"Test Tablet",Platform:"ios",Transports:[]mobile.Transport{{Target:"native-tablet",Medium:"usb",State:"available",Verified:true}}}
    for _,d:=range []mobile.Device{phone,tablet}{if e:=m.Remember(d,mobile.Network{},"");e!=nil{t.Fatal(e)}}
    if e:=m.Remember(phone,mobile.Network{SSID:"test",Interface:"test0",Subnet:"192.0.2.0/24"},"192.0.2.1:4321");e!=nil{t.Fatal(e)}
    root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m),Runtime:&credentialRuntime{}});if e!=nil{t.Fatal(e)};var out bytes.Buffer;root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"remove",phone.DisplayID(),phone.Name})
    if e=root.Execute();e!=nil{t.Fatal(e)};if !strings.Contains(out.String(),"Succeeded: 1")||!strings.Contains(out.String(),"Duplicates skipped: 1"){t.Fatal(out.String())}
    history,e:=m.LoadHistory();if e!=nil||len(history)!=1||history[0].ID!=tablet.ID{t.Fatal("wrong history removed",history,e)}
    root,e=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m),Runtime:&credentialRuntime{}});if e!=nil{t.Fatal(e)};root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"remove",tablet.Name});if e=root.Execute();e!=nil{t.Fatal(e)}
    history,e=m.LoadHistory();if e!=nil||len(history)!=0{t.Fatal(history,e)}
    // A later verified observation records the device again; remove is not ignore.
    if e=m.Remember(phone,mobile.Network{},"");e!=nil{t.Fatal(e)};history,e=m.LoadHistory();if e!=nil||len(history)!=1{t.Fatal(history,e)}
}

func TestFerrieDependencyInstallOnlyWhenMissing(t *testing.T){
    for _,present:=range []bool{true,false}{
        r:=mobile.New(t.TempDir());installed:=present;calls:=0
        r.Lookup=func(name string)(string,error){if name=="ferrie"&&installed{return "/fixture/ferrie",nil};if name=="brew"{return "/fixture/brew",nil};return "",os.ErrNotExist}
        r.Run=func(_ context.Context,path string,args ...string)([]byte,error){calls++;if path!="/fixture/brew"||strings.Join(args," ")!="install --quiet leo1394/ferrie/ferrie"{t.Fatal(path,args)};installed=true;return nil,nil}
        binary,e:=mobilecli.EnsureFerrie(context.Background(),r);if e!=nil||binary!="/fixture/ferrie"{t.Fatal(binary,e)};want:=1;if present{want=0};if calls!=want{t.Fatal(calls)}
    }
}
func TestFerrieDependencyFailureDoesNotRetry(t *testing.T){
    r:=mobile.New(t.TempDir());calls:=0;r.Lookup=func(name string)(string,error){if name=="brew"{return "/fixture/brew",nil};return "",os.ErrNotExist}
    r.Run=func(context.Context,string,...string)([]byte,error){calls++;return nil,errors.New("exit status 1")}
    if _,e:=mobilecli.EnsureFerrie(context.Background(),r);e==nil||!strings.Contains(e.Error(),"dependency installation failed"){t.Fatal(e)};if calls!=1{t.Fatal(calls)}
}

func TestOfflineIOSListingFeedsRemovalCandidates(t *testing.T){
    m:=mobile.New(filepath.Join(t.TempDir(),"store"))
    m.Lookup=func(name string)(string,error){if name=="xcrun"{return "/fixture/xcrun",nil};return "",os.ErrNotExist}
    m.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
        for i,arg:=range args{if arg=="--json-output"{return nil,os.WriteFile(args[i+1],[]byte(`{"info":{"outcome":"success"},"result":{"devices":[{"hardwareProperties":{"udid":"offline-phone","platform":"iOS","reality":"physical"},"connectionProperties":{"pairingState":"paired","transportType":"localNetwork"},"deviceProperties":{"name":"Offline Phone"}}]}}`),0600)}}
        return nil,errors.New("unexpected discovery call")
    }
    root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m)});if e!=nil{t.Fatal(e)};var out bytes.Buffer;root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"devices","--mobile","--json"})
    if e=root.Execute();e!=nil{t.Fatal(e)}
    rows,e:=mobileHistoryProfiles(store.Store{Root:m.Root});if e!=nil||len(rows)!=1{t.Fatalf("listed offline iOS missing from removal candidates: %d, %v",len(rows),e)}
    history,e:=m.LoadHistory();if e!=nil||!history[0].LastSuccess.IsZero()||history[0].Endpoint!=""{t.Fatal("offline discovery invented a successful connection",e)}
    lookup:=m.Lookup
    m.Lookup=func(string)(string,error){t.Fatal("removal invoked native tools");return "",os.ErrNotExist}
    root,e=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m),Runtime:&credentialRuntime{}});if e!=nil{t.Fatal(e)};root.SetOut(&out);root.SetErr(&out);root.SetArgs([]string{"remove",rows[0].ID})
    if e=root.Execute();e!=nil{t.Fatal(e)};history,e=m.LoadHistory();if e!=nil||len(history)!=0{t.Fatal("offline metadata not removed",e)}
    m.Lookup=lookup;out.Reset();root.SetArgs([]string{"devices","--mobile","--json"})
    if e=root.Execute();e!=nil{t.Fatal(e)};if strings.Contains(out.String(),rows[0].ID){t.Fatal("removed offline device reappeared")}
    history,e=m.LoadHistory();if e!=nil||len(history)!=0{t.Fatal("removed offline history recreated",e)}
}

func TestRemoveOfflineAndroid(t *testing.T){
    for _,tc:=range []struct{name,target string;known bool}{
        {"first discovered offline","192.0.2.1:4321",false},
        {"known USB","serial",true},
        {"known wireless","192.0.2.1:4321",true},
    }{t.Run(tc.name,func(t *testing.T){
        m:=mobile.New(filepath.Join(t.TempDir(),"store"));state:="offline";serial:="serial"
        m.Lookup=func(name string)(string,error){if name=="adb"{return "/fixture/adb",nil};return "",os.ErrNotExist}
        m.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
            if args[0]=="devices"{return []byte("List of devices attached\n"+tc.target+" "+state+" model:Fixture\n"),nil}
            if strings.Join(args," ")=="-s "+tc.target+" shell getprop ro.serialno"&&state=="device"{return []byte(serial),nil}
            return nil,errors.New("unexpected ADB call")
        }
        root,e:=New(Options{Store:store.Store{Root:m.Root},Mobile:mobilecli.New(m),Runtime:&credentialRuntime{}});if e!=nil{t.Fatal(e)}
        var out bytes.Buffer;root.SetOut(&out);root.SetErr(&bytes.Buffer{})
        list:=func(){t.Helper();out.Reset();root.SetArgs([]string{"devices","--mobile","--json"});if e:=root.Execute();e!=nil{t.Fatal(e)}}
        id:=tc.target;if tc.known{state="device";list();state="offline";id=serial}
        list();displayID:=(mobile.Device{Platform:"android",ID:id}).DisplayID()
        if !strings.Contains(out.String(),displayID)||strings.Count(out.String(),`"platform":"android"`)!=1{t.Fatal(out.String())}
        root.SetArgs([]string{"remove",displayID});if e:=root.Execute();e!=nil{t.Fatal(e)}
        list();if strings.Contains(out.String(),`"platform":"android"`){t.Fatal(out.String())}
        history,e:=m.LoadHistory();if e!=nil||len(history)!=0{t.Fatal(history,e)}
        state="device";serial="replacement";list();state="offline";list()
        if !strings.Contains(out.String(),(mobile.Device{Platform:"android",ID:serial}).DisplayID())||strings.Count(out.String(),`"platform":"android"`)!=1{t.Fatal(out.String())}
    })}
}

func executeMobile(t *testing.T,s store.Store,args ...string)(string,error){t.Helper();cmd,err:=New(Options{Store:s,Mobile:mobilecli.New(mobile.New(s.Root))});if err!=nil{t.Fatal(err)};var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs(args);err=cmd.Execute();return out.String(),err}
