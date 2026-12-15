package mobile

import (
    "context"
    "strconv"
    "strings"
    "time"
)

// SystemInfo contains only the device properties shown in a profile.
type SystemInfo struct{
    OSVersion string `json:"osVersion,omitempty"`
    BuildNumber string `json:"buildNumber,omitempty"`
    Make string `json:"make,omitempty"`
    Model string `json:"model,omitempty"`
    ProductType string `json:"productType,omitempty"`
    Architecture string `json:"architecture,omitempty"`
    APILevel int `json:"apiLevel,omitempty"`
    SecurityPatch string `json:"securityPatch,omitempty"`
}

func systemValue(value string)string{
    value=strings.TrimSpace(value)
    if len(value)>160||Safe(value)!=value||strings.EqualFold(value,"unknown"){return ""}
    return value
}

func (s SystemInfo)Clean()SystemInfo{
    s.OSVersion=systemValue(s.OSVersion)
    s.BuildNumber=systemValue(s.BuildNumber)
    s.Make=systemValue(s.Make)
    s.Model=systemValue(s.Model)
    s.ProductType=systemValue(s.ProductType)
    s.Architecture=systemValue(s.Architecture)
    s.SecurityPatch=systemValue(s.SecurityPatch)
    if s.APILevel<1||s.APILevel>999{s.APILevel=0}
    return s
}

// Probe only an already verified transport. Recheck the serial in the same
// request before attaching any properties to the cached phone identity.
const androidSystemQuery="getprop ro.serialno; getprop ro.build.version.release; getprop ro.build.id; getprop ro.product.manufacturer; getprop ro.product.model; getprop ro.product.device; getprop ro.product.cpu.abi; getprop ro.build.version.sdk; getprop ro.build.version.security_patch"

func(r *Runtime)androidSystem(ctx context.Context,d Device)SystemInfo{
    t:=d.Preferred()
    if !t.Verified||t.State!="available"||ctx.Err()!=nil{return SystemInfo{}}
    adb,err:=r.Tool("adb");if err!=nil{return SystemInfo{}}
    data,err:=r.Run(ctx,adb,"-s",t.Target,"shell",androidSystemQuery)
    if err!=nil||len(data)>2048{return SystemInfo{}}
    values:=strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(data),"\r\n","\n"),"\n"),"\n")
    if len(values)!=9||values[0]!=d.ID{return SystemInfo{}}
    api,_:=strconv.Atoi(values[7])
    return (SystemInfo{OSVersion:values[1],BuildNumber:values[2],Make:values[3],Model:values[4],
        ProductType:values[5],Architecture:values[6],APILevel:api,SecurityPatch:values[8]}).Clean()
}

func(r *Runtime)CollectSystems(ctx context.Context,rows []Device){
    // Keep the whole batch bounded even with several slow wireless devices.
    probe,cancel:=context.WithTimeout(ctx,time.Second);defer cancel()
    for i,d:=range rows{
        if d.Platform=="android"{rows[i].System=r.androidSystem(probe,d)}
    }
}

// Keep the last complete software observation when an offline listing or a
// transient tool failure only reports hardware. Never mix different builds.
func(s SystemInfo)WithCache(old SystemInfo)SystemInfo{
    if s.OSVersion==""&&s.BuildNumber==""{
        s.OSVersion=old.OSVersion;s.BuildNumber=old.BuildNumber
        s.APILevel=old.APILevel;s.SecurityPatch=old.SecurityPatch
    }
    if s.Make==""{s.Make=old.Make}
    if s.Model==""{s.Model=old.Model}
    if s.ProductType==""{s.ProductType=old.ProductType}
    if s.Architecture==""{s.Architecture=old.Architecture}
    return s.Clean()
}
