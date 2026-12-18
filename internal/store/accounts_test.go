package store

import (
    "os"
    "errors"
    "path/filepath"
    "testing"
    "strings"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestMySQLRegistrationAndAccountIsolation(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    ssh,_,err:=s.Add("reader","example.com",3306);if err!=nil{t.Fatal(err)}
    before,err:=os.ReadFile(filepath.Join(s.Root,"devices.json"));if err!=nil{t.Fatal(err)}
    p,a,pending,err:=s.PrepareMySQL("reader","example.com",3306,"analytics","");if err!=nil||!pending{t.Fatal(err)}
    after,_:=os.ReadFile(filepath.Join(s.Root,"devices.json"));if string(before)!=string(after){t.Fatal("prepare wrote account/device before authentication")}
    p,err=s.RegisterMySQL(p,a);if err!=nil{t.Fatal(err)}
    if sameCredential(ssh,p){t.Fatal("database shares SSH credential")}
    q,b,pending,err:=s.PrepareMySQL("reader","example.com",3306,"other","");if err!=nil||pending||b.ID!=a.ID||q.ID!=p.ID||q.Database!="other"{t.Fatal("instance not reused",err)}
    if _,err=s.RegisterMySQL(q,b);err==nil{t.Fatal("duplicate registration")}
    if !sameCredential(p,q){t.Fatal("database account relation missing")}
    var referenced *AccountReferencedError
    err=s.RemoveAccount(a.ID,func(Account)error{t.Fatal("referenced credential deletion attempted");return nil})
    if !errors.As(err,&referenced)||len(referenced.Devices)!=1||referenced.Devices[0].ID!=p.ID{t.Fatal("reference list incomplete",err)}
    _,_,pending,err=s.PrepareMySQL("reader","example.com",3306,"analytics","");if err!=nil||pending{t.Fatal("existing device not found",err)}
    called:=false;if err:=s.Remove(p.ID,func(_ janus.Profile)error{called=true;return nil});err!=nil||called{t.Fatal("shared database credential removed",err)}
    accounts,err:=s.Accounts();if err!=nil||len(accounts)!=1{t.Fatal("account metadata lost",err)}
}

func TestMySQLTransportPersistence(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    prepare:=func(mode string)(janus.Profile,Account,bool,error){return s.PrepareMySQL("reader","db.example",3306,"","",mode)}
    p,a,_,err:=prepare("disabled");if err!=nil{t.Fatal(err)}
    p,err=s.RegisterMySQL(p,a);if err!=nil{t.Fatal(err)}
    saved,_,pending,err:=prepare("auto");if err!=nil||pending||saved!=p{t.Fatal("saved plaintext device was not reused",err)}
    if _,_,_,err:=prepare("verify");err==nil{t.Fatal("strict request silently reused plaintext")}
    pin:=strings.Repeat("ab",32)
    next,err:=s.SaveMySQLTransport(p,a,"auto",pin);if err!=nil{t.Fatal(err)}
    if next.ID!=p.ID||next.DatabaseTLSPin!=pin||next.DatabaseTLS!="auto"{t.Fatal("upgrade changed identity or lost fingerprint")}
    if _,err=s.SaveMySQLTransport(p,a,"auto","");err==nil{t.Fatal("stale update succeeded")}
    if _,err=s.SaveMySQLTransport(next,a,"disabled","");err==nil{t.Fatal("downgraded a pinned device")}
    if _,err=s.SaveMySQLTransport(next,a,"auto","bad");err==nil{t.Fatal("saved malformed fingerprint")}
    if _,_,_,err=prepare("verify");err==nil{t.Fatal("strict request silently reused a pin")}
    saved,_,pending,err=prepare("auto");if err!=nil||pending||saved!=next{t.Fatal("pin was not persisted",err)}
    other,_,pending,err:=s.PrepareMySQL("reader","db.example",3306,"other","","auto")
    if err!=nil||pending||other.ID!=p.ID||other.DatabaseTLSPin!=pin{t.Fatal("session did not inherit its instance pin")}
    rotated:=strings.Repeat("cd",32)
    next,err=s.SaveMySQLTransport(next,a,"auto",rotated);if err!=nil{t.Fatal(err)}
    if current,err:=s.Get(p.ID);err!=nil||current!=next||current.DatabaseTLSPin!=rotated{t.Fatal("fingerprint rotation not persisted")}
}

func TestAccountReplacementCompareAndSwap(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    p,a,_,err:=s.PrepareMySQL("reader","example.com",3306,"","");if err!=nil{t.Fatal(err)}
    p,err=s.RegisterMySQL(p,a);if err!=nil{t.Fatal(err)}
    next:=a;next.Revision++;next.CredentialID="account:00000000000000000000000000000001"
    if err:=s.ReplaceAccount(a,next);err!=nil{t.Fatal(err)}
    if err:=s.ReplaceAccount(a,next);err==nil{t.Fatal("stale verification overwrote account")}
    called:=false;if err:=s.RemoveAccount(a.ID,func(Account)error{called=true;return nil});err==nil||called{t.Fatal("referenced account deleted")}
    got,err:=s.Get(p.ID);if err!=nil||got.AccountID!=a.ID{t.Fatal("replacement changed target binding",err)}
}

func TestAccountIDMigrationPreservesKeychainAndBindings(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    p,a,_,err:=s.PrepareMySQL("reader","example.com",3306,"","");if err!=nil{t.Fatal(err)}
    if len(a.ID)!=36||!strings.HasPrefix(a.ID,"janusacc-"){t.Fatal("invalid account namespace")}
    old:="account:0123456789abcdef0123456789abcdef";a.ID=old;a.CredentialID="";p.AccountID=old
    doc:=document{Schema:1,Accounts:[]Account{a},Profiles:[]janus.Profile{p}}
    normalizeAccounts(&doc)
    if doc.Accounts[0].CredentialID!=old||doc.Accounts[0].ID!=CanonicalAccountID(old)||doc.Profiles[0].AccountID!=doc.Accounts[0].ID{t.Fatal("migration changed credential or lost relation")}
    if err:=s.saveDocument(doc);err!=nil{t.Fatal(err)}
    if CanonicalAccountID("janusacc-acc063ec-6fd3-ca2d-d086-0413b51103a6")!="janusacc-6fd3-ca2d-d086-0413b51103a6"{t.Fatal("previous ID alias lost")}
    got,err:=s.Account(old);if err!=nil||got.ID!=doc.Accounts[0].ID||got.CredentialID!=old{t.Fatal("legacy lookup failed",err)}
    p.ID="database:"+strings.TrimPrefix(got.ID,"janusacc-");p.AccountID=got.ID
    if err:=s.saveDocument(document{Schema:1,Accounts:[]Account{got},Profiles:[]janus.Profile{p}});err==nil{t.Fatal("cross-kind ID collision accepted")}
}

func TestIAMBindingAndHostIsolation(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    for _,host:=range []string{"","https://iam.example.test","iam.example.test:443","user@iam.example.test","iam..test","iam.example.test/path","iam.example.test?x","iam.example.test.","iam.example.test#fragment","iam.example.test\n"}{
        if _,err:=s.PrepareCLIAccount("alice","stage",host,"iam");err==nil{t.Fatalf("accepted invalid host %q",host)}
    }
    a,err:=s.PrepareCLIAccount("alice","stage","IAM.Example.test","IAM");if err!=nil{t.Fatal(err)}
    if a.Host!="iam.example.test"||a.Port!=443||a.IAMNamespace!="iam"{t.Fatal("IAM destination not normalized")}
    if err:=s.RegisterCLIAccount(a);err!=nil{t.Fatal(err)}
    if _,err:=s.PrepareCLIAccount(a.User,a.Environment,a.Host,"other");err==nil{t.Fatal("duplicate account accepted")}
    b,err:=s.PrepareCLIAccount(a.User,a.Environment,"iam.other.test","iam");if err!=nil{t.Fatal(err)}
    if err:=s.RegisterCLIAccount(b);err!=nil{t.Fatal(err)}
    if a.CredentialID==b.CredentialID||a.Name==b.Name{t.Fatal("cross-host account collision")}
    changed:=a;changed.Revision++;changed.Host=b.Host
    if err:=s.ReplaceAccount(a,changed);err==nil{t.Fatal("credential moved to another host")}
    changed.Host=a.Host;changed.IAMNamespace="other"
    if err:=s.ReplaceAccount(a,changed);err==nil{t.Fatal("header namespace changed during rotation")}
}

func TestLegacyIAMRequiresNewHostBoundCredential(t *testing.T){
    s:=Store{Root:filepath.Join(t.TempDir(),"base")}
    a,err:=s.PrepareCLIAccount("alice","test","iam.example.test","iam");if err!=nil{t.Fatal(err)}
    a.Provider="example";a.Name="example:test:alice";a.IAMNamespace=""
    if err:=s.saveDocument(document{Schema:1,Accounts:[]Account{a}});err!=nil{t.Fatal(err)}
    current,err:=s.Account(a.ID);if err!=nil{t.Fatal(err)}
    if current.Provider!=IAMProvider||current.IAMNamespace!="example"||current.Host!=a.Host||current.CredentialID!=a.CredentialID||!current.IAMNeedsRotation{t.Fatal("legacy account not isolated")}
    next:=current;next.Revision++;next.IAMNeedsRotation=false
    if err:=s.ReplaceAccount(current,next);err==nil{t.Fatal("legacy credential reused without rotation")}
    id,err:=newAccountID();if err!=nil{t.Fatal(err)};next.CredentialID=initialCredentialID(id)
    if err:=s.ReplaceAccount(current,next);err!=nil{t.Fatal(err)}
    if saved,err:=s.Account(a.ID);err!=nil||saved!=next{t.Fatal("rotation not saved",err)}
}
