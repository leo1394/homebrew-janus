package cli

import (
    "errors"
    "fmt"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Profile selection and completion use only local records. Multiple network
// observations of one phone must produce a single candidate.
func profileDevices(s store.Store,onlyMobile bool)([]janus.Profile,map[string]mobileapi.Phone,error){
    rows,err:=savedDevices(s);if err!=nil{return nil,nil,err}
    if onlyMobile{
        selected:=rows[:0]
        for _,p:=range rows{if p.IsSQLite(){selected=append(selected,p)}}
        rows=selected
    }
    history,err:=mobileapi.Phones(s.Root);if err!=nil{return nil,nil,err}
    phones:=make(map[string]mobileapi.Phone)
    for _,h:=range history{
        id:=mobileapi.DisplayID(h.Platform+"\x00"+h.ID)
        if _,ok:=phones[id];ok{continue}
        for _,row:=range rows{if displayID(row.ID)==id{return nil,nil,errors.New("AMBIGUOUS_TARGET: conflicting saved device IDs")}}
        phones[id]=h
        rows=append(rows,janus.Profile{ID:id,Name:h.Name,Platform:h.Platform,Type:h.Medium})
    }
    return rows,phones,nil
}

func resolveProfile(rows []janus.Profile,phones map[string]mobileapi.Phone,q string)(janus.Profile,error){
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

func mobileHistoryProfiles(s store.Store)([]janus.Profile,error){
    rows,_,err:=profileDevices(s,true)
    var phones []janus.Profile
    for _,p:=range rows{if !p.IsSQLite(){phones=append(phones,p)}}
    return phones,err
}
