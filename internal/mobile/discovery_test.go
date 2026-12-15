package mobile

import (
    "context"
    "errors"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

// Synthetic protocol fixtures, not device UI or live-device acceptance tests.
func TestADBIdentityMergeAndPriority(t *testing.T){
    r:=New(t.TempDir());r.Lookup=func(string)(string,error){return "/fixture/adb",nil}
    r.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
        if args[0]=="devices"{return []byte("List of devices attached\nusb-id device usb:1 model:Test_Phone\n192.0.2.1:1234 device model:Test_Phone\nemulator-5554 device model:Emulator\n"),nil}
        if strings.Join(args[2:]," ")!="shell getprop ro.serialno"{t.Fatal(args)}
        return []byte("stable-device\n"),nil
    }
    rows,e:=r.android(context.Background());if e!=nil{t.Fatal(e)};rows=Merge(rows)
    if len(rows)!=1||rows[0].ID!="stable-device"||len(rows[0].Transports)!=2||rows[0].Preferred().Medium!="usb"{t.Fatal(rows)}
    for i:=range rows[0].Transports{if rows[0].Transports[i].Medium=="usb"{rows[0].Transports[i].State="unauthorized"}}
    if rows[0].Preferred().Medium!="wireless"{t.Fatal(rows)}
}
func TestADBUnknownIdentityDoesNotMerge(t *testing.T){
    rows,e:=ParseADB([]byte("List of devices attached\none unauthorized usb:1 model:Same\ntwo offline usb:2 model:Same\n"));if e!=nil{t.Fatal(e)}
    if len(Merge(rows))!=2{t.Fatal("merged unverified identities")}
    if _,e=ParseADB([]byte("broken output"));e==nil{t.Fatal("accepted malformed discovery")}
}

func TestSystemProbeChecksIdentityAndPreservesCache(t *testing.T){
    r:=New(filepath.Join(t.TempDir(),"history"))
    r.Lookup=func(string)(string,error){return "/fixture/adb",nil}
    calls:=0
    r.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
        calls++
        if len(args)!=4||args[1]!="usb"||args[3]!=androidSystemQuery{t.Fatal("unexpected system query")}
        return []byte("another-phone\n15\nXYZ\nExample\nOther\ndevice\narm64-v8a\n35\n2025-01-01\n"),nil
    }
    d:=Device{ID:"original",Platform:"android",Name:"Phone",Transports:[]Transport{{Target:"usb",Medium:"usb",State:"available",Verified:true}},System:SystemInfo{OSVersion:"14",BuildNumber:"ABC",APILevel:34}}
    if err:=r.Remember(d,Network{},"");err!=nil{t.Fatal(err)}
    d.System=SystemInfo{}
    rows:=[]Device{d}
    r.CollectSystems(context.Background(),rows)
    if rows[0].System.OSVersion!=""{t.Fatal("attached data from a different phone")}
    if err:=r.CaptureHistory(context.Background(),rows);err!=nil{t.Fatal(err)}
    stored,err:=r.LoadHistory()
    if err!=nil||len(stored)!=1||stored[0].System.OSVersion!="14"||stored[0].System.APILevel!=34{t.Fatal("lost cached version",err)}
    rows[0].Transports[0].Verified=false
    r.CollectSystems(context.Background(),rows)
    if calls!=1{t.Fatal("probed an unverified phone")}
}
func TestCorePhysicalConnectedOnly(t *testing.T){
    data:=[]byte(`{"info":{"outcome":"success"},"result":{"devices":[
      {"hardwareProperties":{"udid":"phone","platform":"iOS","reality":"physical"},"deviceProperties":{"name":"Phone"},"connectionProperties":{"pairingState":"paired","tunnelState":"connected","transportType":"wired"}},
      {"properties":{"hardware":{"udid":"phone","platform":"iOS","reality":"physical"},"state":{"name":"Phone"},"connection":{"pairingState":"paired","state":"connected","transportType":"localNetwork"}}},
      {"hardwareProperties":{"udid":"offline","platform":"iOS","reality":"physical"},"connectionProperties":{"pairingState":"paired"}},
      {"hardwareProperties":{"udid":"sim","platform":"iOS","reality":"simulated"},"connectionProperties":{"state":"connected"}}
    ]}}`)
    rows,e:=ParseCore(data);if e!=nil{t.Fatal(e)};rows=Merge(rows);if len(rows)!=1||len(rows[0].Transports)!=2||rows[0].Preferred().Medium!="usb"{t.Fatal(rows)}
    if _,e=ParseCore([]byte(`{"result":{}}`));e==nil{t.Fatal("missing schema accepted")}
}
func TestHistoryPrivateAndUnknownNetwork(t *testing.T){
    r:=New(filepath.Join(t.TempDir(),"private"));d:=Device{ID:"serial",Name:"Phone",Platform:"android",Transports:[]Transport{{Target:"192.0.2.1:1234",Medium:"wireless",State:"available",Verified:true}}}
    if e:=r.Remember(d,Network{},d.Preferred().Target);e!=nil{t.Fatal(e)};if _,e:=os.Stat(r.Root);!errors.Is(e,os.ErrNotExist){t.Fatal("unknown network wrote history")}
    n:=Network{"fixture-network","test0","192.0.2.0/24"}
    for i:=0;i<2;i++{if e:=r.Remember(d,n,d.Preferred().Target);e!=nil{t.Fatal(e)}}
    rows,e:=r.LoadHistory();if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
    path:=filepath.Join(r.Root,"mobile","history.json");st,_:=os.Stat(path);if st.Mode().Perm()!=0600{t.Fatal(st.Mode())}
    if e=os.Remove(path);e!=nil{t.Fatal(e)};if e=os.Symlink(filepath.Join(t.TempDir(),"absent"),path);e!=nil{t.Fatal(e)}
    if _,e=r.LoadHistory();e==nil{t.Fatal("followed history symlink")}
}
func TestEndpointRequiresLiteralAddress(t *testing.T){
    for _,v:=range []string{"host:1234","192.0.2.1:0","192.0.2.1:99999","-evil","192.0.2.1:http"}{if ValidEndpoint(v){t.Fatal(v)}}
    if !ValidEndpoint("192.0.2.1:1234")||!ValidEndpoint("[2001:db8::1]:1234"){t.Fatal("valid endpoint rejected")}
}
func TestRevalidationRejectsChangedIdentity(t *testing.T){
    r:=New(t.TempDir());r.Lookup=func(name string)(string,error){if name=="adb"{return "/fixture/adb",nil};return "",os.ErrNotExist}
    r.Run=func(_ context.Context,_ string,args ...string)([]byte,error){if args[0]=="devices"{return []byte("List of devices attached\n192.0.2.1:1234 device model:Phone\n"),nil};return []byte("replacement"),nil}
    old:=Device{ID:"original",Platform:"android",Transports:[]Transport{{Target:"192.0.2.1:1234",Medium:"wireless",State:"available",Verified:true}}}
    if _,e:=r.Revalidate(context.Background(),old);e==nil{t.Fatal("identity changed but accepted")}
}

func TestHistoryLockDoesNotBlockDiscovery(t *testing.T){
    dir:=filepath.Join(t.TempDir(),"mobile");unlock,e:=historyLock(dir);if e!=nil{t.Fatal(e)};defer unlock()
    second,e:=historyLock(dir);if e==nil{second();t.Fatal("concurrent writer was accepted")}
}

func TestCoreCommandUsesSupportedTimeout(t *testing.T){
    r:=New(t.TempDir());r.Lookup=func(string)(string,error){return "/fixture/xcrun",nil}
    r.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
        var path string
        for i,arg:=range args{if arg=="--timeout"&&args[i+1]!="5"{t.Fatalf("devicectl rejects timeout below 5 seconds: %s",args[i+1])};if arg=="--json-output"{path=args[i+1]}}
        return nil,os.WriteFile(path,[]byte(`{"info":{"outcome":"success"},"result":{"devices":[]}}`),0600)
    }
    if _,e:=r.CoreJSON(context.Background(),"list","devices");e!=nil{t.Fatal(e)}
}

func TestMobileDisplayUUIDIsStableAndScoped(t *testing.T){
    usb:=Device{ID:"short123",Platform:"android",Transports:[]Transport{{Target:"usb",Medium:"usb",Verified:true}}}
    wireless:=usb;wireless.Transports=[]Transport{{Target:"192.0.2.4:1234",Medium:"wireless",Verified:true}}
    id:=usb.DisplayID();if len(id)!=36||id[14]!='5'||id[8]!='-'||id[13]!='-'||id[18]!='-'||id[23]!='-'{t.Fatal("not UUIDv5",id)}
    if id!=wireless.DisplayID(){t.Fatal("transport changed stable display ID")}
    other:=usb;other.Platform="ios";if id==other.DisplayID(){t.Fatal("platform collision")};other=usb;other.ID="other";if id==other.DisplayID(){t.Fatal("identity collision")}
}
func TestDiscoveryWarningReportsFailureStage(t *testing.T){
    warning:=discoveryWarning("iOS",context.DeadlineExceeded)
    if !strings.Contains(warning,"timed out")||strings.Contains(warning,"device trust"){t.Fatal(warning)}
    warning=discoveryWarning("iOS",errors.New("unsupported CoreDevice schema or discovery failed"))
    if !strings.Contains(warning,"response was not recognized"){t.Fatal(warning)}
}

func TestToolExitFailureIsReported(t *testing.T){
    script:=filepath.Join(t.TempDir(),"tool");if e:=os.WriteFile(script,[]byte("#!/bin/sh\nexit 64\n"),0700);e!=nil{t.Fatal(e)}
    _,e:=run(context.Background(),script);if e==nil{t.Fatal("tool exit lost")}
    warning:=discoveryWarning("iOS",e);if !strings.Contains(warning,"exit 64"){t.Fatal(warning)}
    r:=New(t.TempDir());r.Lookup=func(name string)(string,error){if name=="xcrun"||name=="adb"{return script,nil};return "",os.ErrNotExist}
    _,warnings:=r.Discover(context.Background());if !strings.Contains(strings.Join(warnings,"\n"),"iOS discovery command failed (exit 64)"){t.Fatal("discovery discarded tool failure",warnings)}
}

func TestHistoricalDevicesRemainOfflineAndDoNotDuplicateLive(t *testing.T){
    r:=New(filepath.Join(t.TempDir(),"history"));d:=Device{ID:"fixture",Name:"Phone",Platform:"android",Transports:[]Transport{{Target:"fixture",Medium:"usb",State:"available",Verified:true}}}
    if e:=r.CaptureHistory(context.Background(),[]Device{d});e!=nil{t.Fatal(e)}
    rows,e:=r.WithHistory(nil);if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
    if rows[0].Preferred().State!="offline"||rows[0].Preferred().Medium!="usb"||rows[0].DisplayID()!=d.DisplayID(){t.Fatal(rows)}
    rows,e=r.WithHistory([]Device{d});if e!=nil||len(rows)!=1||rows[0].Preferred().State!="available"{t.Fatal(rows,e)}
}
