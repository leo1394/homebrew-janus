package store

import (
    "errors"
    "strings"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Legacy IDs and names remain valid for lookup, never as extra devices or
// implicit authority to remove a combined device.
type databaseAlias struct{
    ID string `json:"id"`
    Name string `json:"name"`
    DeviceID string `json:"deviceId"`
    AccountID string `json:"accountId"`
}

func validateDatabaseAliases(doc document)error{
    if len(doc.DatabaseAliases)==0{return nil}
    if len(doc.DatabaseAliases)>2000{return errors.New("database alias limit reached")}
    devices:=map[string]janus.Profile{}
    ids,names:=map[string]bool{},map[string]bool{}
    for _,p:=range doc.Profiles{devices[p.ID]=p;ids[p.ID]=true;names[strings.ToLower(p.Name)]=true}
    for _,a:=range doc.DatabaseAliases{
        p,ok:=devices[a.DeviceID];name:=strings.ToLower(a.Name)
        if !ok||!p.IsNetworkDatabase()||p.AccountID!=a.AccountID||!strings.HasPrefix(a.ID,"database:")||!idPattern.MatchString(a.ID)||ids[a.ID]||names[name]||ValidateDeviceName(a.Name)!=nil{return errors.New("invalid or conflicting legacy database alias")}
        ids[a.ID]=true;names[name]=true
    }
    return nil
}

// Keep the first registered ID. Only coalesce records that differ exclusively
// in ID, display name and selected database. Conflicts remain addressable by ID.
func normalizeDatabaseDevices(doc *document){
    first:=map[string]janus.Profile{}
    conflicts:=map[string]bool{}
    for _,p:=range doc.Profiles{
        if !p.IsNetworkDatabase(){continue}
        key:=deviceKey(p)
        existing,ok:=first[key];if !ok{first[key]=p;continue}
        p.ID=existing.ID;p.Name=existing.Name
        if p.DeviceRecord()!=existing.DeviceRecord(){conflicts[key]=true}
    }
    kept:=doc.Profiles[:0]
    for _,p:=range doc.Profiles{
        if p.IsNetworkDatabase()&&!conflicts[deviceKey(p)]{
            primary:=first[deviceKey(p)]
            if p.ID!=primary.ID{
                for i,a:=range doc.DatabaseAliases{if a.DeviceID==p.ID{doc.DatabaseAliases[i].DeviceID=primary.ID}}
                doc.DatabaseAliases=append(doc.DatabaseAliases,databaseAlias{ID:p.ID,Name:p.Name,DeviceID:primary.ID,AccountID:p.AccountID})
                continue
            }
            p=p.DeviceRecord()
        }
        kept=append(kept,p)
    }
    doc.Profiles=kept
}

func(s Store)DatabaseAlias(query string)(string,error){
    doc,err:=s.readDocument();if err!=nil{return "",err}
    if len(doc.DatabaseAliases)==0{return "",nil}
    // A historical name must never shadow a current device ID.
    for _,p:=range doc.Profiles{
        _,short,ok:=strings.Cut(p.ID,":")
        if strings.EqualFold(p.ID,query)||(ok&&strings.EqualFold(short,query)){return "",nil}
    }
    for _,a:=range doc.DatabaseAliases{
        if strings.EqualFold(a.ID,query)||strings.EqualFold(strings.TrimPrefix(a.ID,"database:"),query){return a.DeviceID,nil}
    }
    for _,a:=range doc.DatabaseAliases{if strings.EqualFold(a.Name,query){return a.DeviceID,nil}}
    return "",nil
}
