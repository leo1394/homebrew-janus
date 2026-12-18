package store

import (
    "errors"
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
    "strings"
)

func TestPostgresDeviceIsolation(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    ssh,_,err:=s.Add("reader","example.com",5432);if err!=nil{t.Fatal(err)}
    my,ma,_,err:=s.PrepareMySQL(ssh.User,ssh.Host,ssh.Port,"app","");if err!=nil{t.Fatal(err)}
    if _,err=s.RegisterMySQL(my,ma);err!=nil{t.Fatal(err)}
    pg,a,pending,err:=s.PrepareDatabase("postgresql",ssh.User,ssh.Host,ssh.Port,"app","","auto")
    if err!=nil||!pending||!pg.IsPostgreSQL()||pg.IsMySQL()||a.ID==ma.ID||a.CredentialID==ma.CredentialID{t.Fatal("wrong provider",err)}
    if rows,_:=s.List();len(rows)!=2{t.Fatal("registered before authentication")}
    if _,err=s.RegisterDatabase(pg,ma);err==nil{t.Fatal("cross-engine binding")}
    if _,err=s.RegisterDatabase(pg,a);err!=nil{t.Fatal(err)}
    if err=s.Rename(pg.ID,"Reports");err!=nil{t.Fatal(err)}
    saved,_,pending,err:=s.PrepareDatabase("postgresql",ssh.User,ssh.Host,ssh.Port,"app","","auto")
    if err!=nil||pending||saved.ID!=pg.ID||saved.Name!="Reports"{t.Fatal(err)}
    other,b,pending,err:=s.PrepareDatabase("postgresql",ssh.User,ssh.Host,ssh.Port,"other","","auto")
    if err!=nil||pending||b.ID!=a.ID||b.CredentialID!=a.CredentialID||other.ID!=pg.ID||other.Name!="Reports"||other.Database!="other"{t.Fatal("wrong database identity",err)}
    if pg.Name!="reader@example.com:5432"{t.Fatal("unexpected device name")}
    if _,err=s.RegisterDatabase(other,b);err==nil{t.Fatal("duplicate registration")}
    record,err:=s.Get(other.ID);if err!=nil||record.Database!=""{t.Fatal("selection persisted",err)}
    for _,tc:=range []struct{user,host string;port int;same bool}{
        {"reader","EXAMPLE.com",5432,true},{"reader","example.com",5433,false},{"other","example.com",5432,false},{"reader","db.example.com",5432,false},
    }{
        target,acc,fresh,err:=s.PrepareDatabase("postgresql",tc.user,tc.host,tc.port,"reports","","auto")
        if err!=nil||fresh==tc.same||(target.ID==pg.ID)!=tc.same||(acc.CredentialID==a.CredentialID)!=tc.same{t.Fatal("wrong device or keychain identity",tc,err)}
    }
    if _,_,_,err=s.PrepareDatabase("unknown",ssh.User,ssh.Host,ssh.Port,"app","");err==nil{t.Fatal("accepted unknown engine")}
    pinned,err:=s.SaveDatabaseTransport(saved,b,"auto",strings.Repeat("a",64));if err!=nil{t.Fatal(err)}
    if _,err=s.SaveDatabaseTransport(pinned,b,"disabled","");err==nil{t.Fatal("pinned device silently downgraded")}
    replacement:=b;replacement.Revision++;replacement.CredentialID="account:"+strings.Repeat("b",32)
    if err=s.ReplaceAccount(b,replacement);err!=nil{t.Fatal(err)}
    if current,err:=s.Account(b.ID);err!=nil||current!=replacement{t.Fatal("rotation lost")}
    if current,err:=s.Account(ma.ID);err!=nil||current.CredentialID!=ma.CredentialID{t.Fatal("rotation crossed providers")}
    denied:=errors.New("cancelled")
    if err=s.RemovePostgres(pg.ID,func(Account)error{return denied});err!=denied{t.Fatal(err)}
    if _,err=s.Get(pg.ID);err!=nil{t.Fatal("lost device after cancellation")}
    deleted:=false
    if err=s.RemovePostgres(pg.ID,func(account Account)error{deleted=account==replacement;return nil});err!=nil||!deleted{t.Fatal(err)}
    if _,err=s.Account(a.ID);err==nil{t.Fatal("device credential retained")}
    if rows,err:=s.List();err!=nil||len(rows)!=2{t.Fatal("remove affected other targets",err)}
}

func TestPostgresLegacyLogin(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    p,a,_,err:=s.PrepareDatabase("postgresql","reader","example.com",5432,"first_db","","auto");if err!=nil{t.Fatal(err)}
    if _,err=s.RegisterDatabase(p,a);err!=nil{t.Fatal(err)}
    raw,err:=os.ReadFile(filepath.Join(s.Root,"devices.json"));if err!=nil||strings.Contains(string(raw),"first_db"){t.Fatal("database leaked into registry",err)}
    doc,err:=s.readDocument();if err!=nil{t.Fatal(err)}
    doc.Profiles[0].Database="first_db";doc.Profiles[0].Name="postgresql:reader@example.com/first_db"
    other:=doc.Profiles[0];other.ID="database:31cc4408-af97-4535-accf-214629573a0c";other.Name="Renamed";other.Database="second_db";other.DatabaseTLSPin=strings.Repeat("b",64)
    doc.Profiles=append(doc.Profiles,other)
    raw,err=json.Marshal(doc);if err!=nil{t.Fatal(err)}
    if err=os.WriteFile(filepath.Join(s.Root,"devices.json"),raw,0600);err!=nil{t.Fatal(err)}
    if _,_,_,err=s.PrepareDatabase("postgresql",p.User,p.Host,p.Port,"new_db","","auto");err==nil{t.Fatal("silently selected legacy trust policy")}
    if original,err:=s.Get(other.ID);err!=nil||original!=other.DeviceRecord(){t.Fatal("incorrect legacy lookup",err)}
    if err=s.RemovePostgres(p.ID,func(Account)error{t.Fatal("shared credential deleted");return nil});err!=nil{t.Fatal(err)}
    next,account,pending,err:=s.PrepareDatabase("postgresql",p.User,p.Host,p.Port,"new_db","","auto")
    if err!=nil||pending||next.ID!=other.ID||next.Name!="Renamed"||next.DatabaseTLSPin!=other.DatabaseTLSPin||account.CredentialID!=a.CredentialID{t.Fatal("lost retained device identity",err)}
}
