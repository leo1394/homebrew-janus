package store

import (
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestDatabaseInstanceMigration(t *testing.T){
    for _,engine:=range []string{"mysql","postgresql"}{t.Run(engine,func(t *testing.T){
        s:=Store{Root:filepath.Join(t.TempDir(),"registry")}
        p,a,_,err:=s.PrepareDatabase(engine,"reader","db.example",5432,"one","","auto");if err!=nil{t.Fatal(err)}
        p.Name="Production"
        if _,err=s.RegisterDatabase(p,a);err!=nil{t.Fatal(err)}
        doc,err:=s.readDocument();if err!=nil{t.Fatal(err)}
        second:=p;second.Name="Reports";second.Database="two";second.ID="database:11111111-2222-3333-4444-555555555555"
        doc.Profiles[0]=p;doc.Profiles=append(doc.Profiles,second)
        write:=func(){data,err:=json.Marshal(doc);if err!=nil{t.Fatal(err)};if err=os.WriteFile(filepath.Join(s.Root,"devices.json"),data,0600);err!=nil{t.Fatal(err)}}
        write()
        rows,err:=s.List();if err!=nil||len(rows)!=1||rows[0]!=p.DeviceRecord(){t.Fatal("incorrect migration",err)}
        if err=s.Rename(p.ID,"Warehouse");err!=nil{t.Fatal(err)}
        for _,q:=range []string{"reports",second.ID,strings.TrimPrefix(second.ID,"database:")}{
            id,err:=s.DatabaseAlias(q);if err!=nil||id!=p.ID{t.Fatal("lost legacy alias",err)}
        }
        if old,err:=s.Get(second.ID);err!=nil||old.ID!=p.ID||old.Database!=""{t.Fatal("old ID is not canonicalized",err)}
        if err=s.Rename(p.ID,"reports");err==nil{t.Fatal("allowed alias collision")}
        next,b,pending,err:=s.PrepareDatabase(engine,p.User,"DB.EXAMPLE",p.Port,"three","","auto")
        if err!=nil||pending||next.ID!=p.ID||next.Name!="Warehouse"||next.Database!="three"||b.CredentialID!=a.CredentialID{t.Fatal("failed to reuse device",err)}
        for _,v:=range []struct{user,host string;port int}{{"writer",p.Host,p.Port},{p.User,"other.example",p.Port},{p.User,p.Host,p.Port+1}}{
            q,c,fresh,err:=s.PrepareDatabase(engine,v.user,v.host,v.port,"one","","auto")
            if err!=nil||!fresh||q.ID==p.ID||c.CredentialID==a.CredentialID{t.Fatal("crossed instance boundary",err)}
        }
        doc.Profiles[1].Name=strings.TrimPrefix(p.ID,"database:")
        write()
        if alias,err:=s.DatabaseAlias(doc.Profiles[1].Name);err!=nil||alias!=""{t.Fatal("legacy name shadowed current ID",err)}
        doc.Profiles[0].Database=""
        doc.Profiles[1].DatabaseTLSPin=strings.Repeat("a",64)
        write()
        rows,err=s.List();if err!=nil||len(rows)!=2{t.Fatal("incompatible trust policies merged",err)}
        if _,_,_,err=s.PrepareDatabase(engine,p.User,p.Host,p.Port,"three","","auto");err==nil{t.Fatal("silently picked a TLS policy")}
    })}
}
