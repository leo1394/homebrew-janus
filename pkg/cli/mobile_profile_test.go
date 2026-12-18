package cli

import (
    "github.com/leo1394/homebrew-janus/internal/mobilecli"
    "bytes"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    sqlite "github.com/leo1394/homebrew-janus/internal/mobilesqlite"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestMobileProfileOffline(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    m:=mobile.New(st.Root)
    m.Lookup=func(string)(string,error){t.Fatal("offline profile invoked discovery");return "",os.ErrNotExist}
    phone:=mobile.Device{ID:"00008020-0000000012345678",Platform:"ios",Name:"测试 iPhone",Transports:[]mobile.Transport{{State:"unavailable",Verified:true,Medium:"usb"}}}
    android:=mobile.Device{ID:"android-serial",Platform:"android",Name:"Demo",Transports:[]mobile.Transport{{State:"available",Verified:true,Medium:"wireless",Target:"192.0.2.1:1234"}}}
    for _,d:=range []mobile.Device{phone,android}{if err:=m.Remember(d,mobile.Network{},"");err!=nil{t.Fatal(err)}}
    if err:=m.Remember(android,mobile.Network{SSID:"private-network",Subnet:"192.0.2.0/24"},"192.0.2.1:1234");err!=nil{t.Fatal(err)}
    db:=sqlite.Target{App:"dev.example.app",Database:"orders",Name:"orders.db",Mobile:phone.DisplayID(),Device:phone.Name,Platform:"ios",Identity:"generation"}
    if err:=sqlite.Save(st,&db);err!=nil{t.Fatal(err)}
    run:=func(args ...string)string{
        t.Helper()
        cmd,err:=New(Options{Store:st,Mobile:mobilecli.New(m)});if err!=nil{t.Fatal(err)}
        var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&out);cmd.SetArgs(args)
        if err=cmd.Execute();err!=nil{t.Fatalf("%v: %v",args,err)}
        if strings.Contains(out.String(),"private-network")||strings.Contains(out.String(),"192.0.2."){t.Fatal("private network data exposed")}
        return out.String()
    }
    for _,key:=range []string{phone.DisplayID(),phone.Name,phone.ID,displayID(db.ID),db.Profile().Name}{
        out:=run("profile",key)
        if !strings.Contains(out,"UDID")||!strings.Contains(out,phone.ID)||!strings.Contains(out,phone.DisplayID()){t.Fatalf("missing iOS identifiers for %s",key)}
        var profile struct{UDID string;Connected,Ready *bool}
        if err:=json.Unmarshal([]byte(run("profile","--mobile",key,"--json")),&profile);err!=nil||profile.UDID!=phone.ID||profile.Connected!=nil||profile.Ready!=nil{t.Fatal("bad cached iOS JSON",err)}
    }
    if out:=run("profile",android.Name,"--json");!strings.Contains(out,`"serial":"android-serial"`)||strings.Contains(out,"udid"){t.Fatal("wrong Android ID")}
    if out:=run("__complete","profile","");!strings.Contains(out,phone.Name)||strings.Count(out,android.DisplayID())!=1||strings.Contains(out,phone.ID){t.Fatal("bad mobile completion")}
    if err:=m.Forget(phone.DisplayID());err!=nil{t.Fatal(err)}
    if out:=run("profile",db.ID);!strings.Contains(out,"orders.db")||strings.Contains(out,"UDID"){t.Fatal("orphaned SQLite profile lost or stale")}
    if _,err:=executeMobile(t,st,"profile",phone.DisplayID());err==nil{t.Fatal("removed phone still resolved")}
}

func TestMobileProfileRefreshAndAmbiguity(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    m:=mobile.New(st.Root)
    for _,id:=range []string{"phone1","phone2"}{
        d:=mobile.Device{ID:id,Platform:"android",Name:"Same",Transports:[]mobile.Transport{{State:"available",Medium:"usb",Verified:true}}}
        if err:=m.Remember(d,mobile.Network{},"");err!=nil{t.Fatal(err)}
    }
    if _,err:=executeMobile(t,st,"profile","Same");err==nil||!strings.Contains(err.Error(),"AMBIGUOUS_TARGET"){t.Fatal("ambiguous device name",err)}
    m.Lookup=func(name string)(string,error){if name=="adb"{return "/fixture/adb",nil};return "",os.ErrNotExist}
    m.Run=func(_ context.Context,_ string,args ...string)([]byte,error){
        if args[0]=="devices"{return []byte("List of devices attached\nphone1 device usb:1 model:New_Name\n"),nil}
        if strings.Contains(strings.Join(args," "),"ro.build.version.release"){
            return []byte("phone1\n14\nUP1A\nSample\nDemo Plus\ndevice\narm64-v8a\n34\n2025-05-01\n"),nil
        }
        return []byte("phone1\n"),nil
    }
    cmd,err:=New(Options{Store:st,Mobile:mobilecli.New(m)});if err!=nil{t.Fatal(err)}
    var out bytes.Buffer;cmd.SetOut(&out);cmd.SetErr(&bytes.Buffer{});cmd.SetArgs([]string{"profile","phone1","--refresh","--json"})
    if err=cmd.Execute();err!=nil{t.Fatal(err)}
    var info mobilecli.PhoneProfile
    if err=json.Unmarshal(out.Bytes(),&info);err!=nil||info.Name!="New Name"||info.Ready==nil||!*info.Ready||info.Connected==nil||!*info.Connected{t.Fatal("missing refreshed status",err)}
    if info.Make!="Sample"||info.OS!="Android"||info.OSVersion!="14"||info.BuildNumber!="UP1A"||info.APILevel!=34||info.Model!="Demo Plus"{t.Fatal("missing Android software or model")}
    text,err:=executeMobile(t,st,"profile","phone1");if err!=nil{t.Fatal(err)}
    for _,field:=range []string{"Make","Sample","Model","Android","OS version","14","UP1A","Demo Plus","2025-05-01","arm64-v8a"}{
        if !strings.Contains(text,field){t.Errorf("missing cached %s",field)}
    }
    if _,err=executeMobile(t,st,"profile","phone1","--database","orders");err==nil{t.Fatal("accepted MySQL option")}
}

func TestPairedIOSSystemProfile(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    m:=mobile.New(st.Root)
    d:=mobile.Device{ID:"phone",Platform:"ios",Name:"Phone",Transports:[]mobile.Transport{{Medium:"usb",State:"unavailable",Verified:true}}}
    if err:=m.Remember(d,mobile.Network{},"");err!=nil{t.Fatal(err)}
    rows,err:=mobile.ParseCore([]byte(`{"info":{"outcome":"success"},"result":{"devices":[
        {"hardwareProperties":{"udid":"phone","platform":"iOS","reality":"physical","marketingName":"iPhone XR","productType":"iPhone11,8"},
         "deviceProperties":{"name":"Phone","osVersionNumber":"18.7.12","osBuildUpdate":"22H390"},
         "connectionProperties":{"pairingState":"paired","tunnelState":"connected","transportType":"wired"}}
    ]}}`))
    if err!=nil||len(rows)!=1{t.Fatal("invalid CoreDevice fixture",err)}
    d.System=rows[0].System
    if err=m.Remember(d,mobile.Network{},"");err!=nil{t.Fatal(err)}
    d.System=mobile.SystemInfo{}
    if err=m.Remember(d,mobile.Network{},"");err!=nil{t.Fatal(err)}
    raw,err:=executeMobile(t,st,"profile",d.DisplayID(),"--json");if err!=nil{t.Fatal(err)}
    var info mobilecli.PhoneProfile
    if err=json.Unmarshal([]byte(raw),&info);err!=nil||info.Make!="Apple"||info.OS!="iOS"||info.OSVersion!="18.7.12"||info.BuildNumber!="22H390"||info.ProductType!="iPhone11,8"||info.UDID!="phone"||info.LastSuccess!=""{t.Fatal("invalid cached iOS profile",err)}
    text,err:=executeMobile(t,st,"profile","Phone")
    if err!=nil||!strings.Contains(text,"iPhone XR")||!strings.Contains(text,"18.7.12")||!strings.Contains(text,"22H390"){t.Fatal("missing iOS details",err)}
}
