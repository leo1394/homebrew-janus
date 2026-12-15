package cli

import (
    "encoding/json"
    "errors"
    "fmt"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Profile selection and completion use only local records. Multiple network
// observations of one phone must produce a single candidate.
func profileDevices(s store.Store,r *mobile.Runtime,onlyMobile bool)([]janus.Profile,map[string]mobile.History,error){
    rows,err:=savedDevices(s);if err!=nil{return nil,nil,err}
    if onlyMobile{
        selected:=rows[:0]
        for _,p:=range rows{if p.IsSQLite(){selected=append(selected,p)}}
        rows=selected
    }
    history,err:=r.LoadHistory();if err!=nil{return nil,nil,err}
    phones:=make(map[string]mobile.History)
    for _,h:=range history{
        id:=(mobile.Device{Platform:h.Platform,ID:h.ID}).DisplayID()
        if old,ok:=phones[id];ok{
            if h.LastSuccess.After(old.LastSuccess){old.LastSuccess=h.LastSuccess;phones[id]=old}
            continue
        }
        phones[id]=h
        rows=append(rows,janus.Profile{ID:id,Name:mobile.Safe(h.Name),Platform:h.Platform,Type:mobile.Safe(h.Medium)})
    }
    return rows,phones,nil
}

func resolveProfile(rows []janus.Profile,phones map[string]mobile.History,q string)(janus.Profile,error){
    // Accept native IDs without putting them in completion suggestions.
    for _,p:=range rows{if strings.EqualFold(p.ID,q)||strings.EqualFold(displayID(p.ID),q){return p,nil}}
    var match *janus.Profile
    for i,p:=range rows{
        h,phone:=phones[p.ID]
        if strings.EqualFold(p.Name,q)||phone&&strings.EqualFold(h.ID,q){
            if match!=nil{return janus.Profile{},errors.New("AMBIGUOUS_TARGET: specify device ID")}
            match=&rows[i]
        }
    }
    if match!=nil{return *match,nil}
    return janus.Profile{},fmt.Errorf("unknown device %q; run 'janus devices --mobile'",q)
}

// Explicit fields keep endpoints, Wi-Fi metadata and transport targets out of
// both output formats. A cached observation cannot prove current availability.
type phoneProfile struct{
    mobile.SystemInfo
    OS string `json:"os"`
    SystemSource string `json:"systemSource,omitempty"`
    ID string `json:"id"`
    Name string `json:"name"`
    Platform string `json:"platform"`
    Type string `json:"type"`
    UDID string `json:"udid,omitempty"`
    Serial string `json:"serial,omitempty"`
    LastSuccess string `json:"lastSuccess,omitempty"`
    Connected *bool `json:"connected"`
    Ready *bool `json:"ready"`
}

func showMobileProfile(cmd *cobra.Command,r *mobile.Runtime,p janus.Profile,h mobile.History,refresh,asJSON bool)error{
    info:=phoneProfile{ID:p.ID,Name:mobile.Safe(h.Name),Platform:h.Platform,Type:mobile.Safe(h.Medium),SystemInfo:h.System.Clean()}
    if info.OSVersion!=""{info.SystemSource="history"}
    if h.Platform=="ios"{info.UDID=h.ID}else if !h.LastSuccess.IsZero(){info.Serial=h.ID}
    if !h.LastSuccess.IsZero(){info.LastSuccess=h.LastSuccess.Format(time.RFC3339)}
    if refresh{
        devices,_:=r.Discover(cmd.Context())
        var match *mobile.Device
        for i,d:=range devices{if d.DisplayID()==p.ID{match=&devices[i];break}}
        if match==nil{return errors.New("mobile device unavailable; omit --refresh to view its cached profile")}
        selected:=[]mobile.Device{*match}
        r.CollectSystems(cmd.Context(),selected)
        if err:=r.CaptureHistory(cmd.Context(),selected);err!=nil{return err}
        info.SystemInfo=selected[0].System.WithCache(info.SystemInfo)
        if selected[0].System.OSVersion!=""{
            info.SystemSource="adb";if h.Platform=="ios"{info.SystemSource="coredevice"}
        }
        live:=mobileSummary(*match)
        info.Name=live.Name;info.Type=live.Type;info.Connected=live.Connected;info.Ready=live.Ready
        if match.Preferred().Verified&&*live.Ready{
            info.LastSuccess=time.Now().UTC().Format(time.RFC3339)
            if h.Platform=="android"{info.Serial=match.ID}
        }
    }
    info.OS="Android"
    if info.Platform=="ios"{
        info.OS="iOS"
        if info.Make==""{info.Make="Apple"}
        if strings.HasPrefix(info.ProductType,"iPad"){info.OS="iPadOS"}
    }
    out:=cmd.OutOrStdout()
    if asJSON{return json.NewEncoder(out).Encode(info)}
    fields:=[][]string{{"Name",info.Name},{"Device ID",info.ID},{"Platform",info.Platform}}
    fields=append(fields,[]string{"OS",info.OS})
    if info.OSVersion!=""{fields=append(fields,[]string{"OS version",info.OSVersion})}else{fields=append(fields,[]string{"OS version","Unknown (refresh when connected)"})}
    if info.BuildNumber!=""{fields=append(fields,[]string{"Build number",info.BuildNumber})}
    if info.APILevel>0{fields=append(fields,[]string{"API level",fmt.Sprint(info.APILevel)})}
    if info.SecurityPatch!=""{fields=append(fields,[]string{"Security patch",info.SecurityPatch})}
    if info.Make!=""{fields=append(fields,[]string{"Make",info.Make})}
    if info.Model!=""{fields=append(fields,[]string{"Model",info.Model})}
    if info.ProductType!=""{fields=append(fields,[]string{"Product type",info.ProductType})}
    if info.Architecture!=""{fields=append(fields,[]string{"Architecture",info.Architecture})}
    if info.UDID!=""{fields=append(fields,[]string{"UDID",info.UDID})}
    if info.Serial!=""{fields=append(fields,[]string{"Serial",info.Serial})}
    if info.Type!=""{fields=append(fields,[]string{"Transport",info.Type})}
    if info.LastSuccess!=""{fields=append(fields,[]string{"Last available",info.LastSuccess})}
    if refresh{
        if info.SystemSource=="history"{fields=append(fields,[]string{"Version source","Local history"})}
        fields=append(fields,[]string{"Connected",status(info.Connected,false)},[]string{"Ready",status(info.Ready,false)})
    }else{fields=append(fields,[]string{"Source","Local history"})}
    _,err:=fmt.Fprint(out,displayTable(fields))
    return err
}
