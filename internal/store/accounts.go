package store

import (
    "crypto/rand"
    "crypto/sha256"
    "fmt"
    "errors"
    "strings"
    "regexp"
    "net/url"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

var accountIDPattern=regexp.MustCompile(`^(janusacc-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|janusacc-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|acc0[0-9a-f]{28}|acc0[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|account:[0-9a-f]{32})$`)
var legacyAccountIDPattern=regexp.MustCompile(`^account:[0-9a-f]{32}$`)

// Normalize public IDs without changing the selected Keychain item.
func CanonicalAccountID(id string)string{
    if legacyAccountIDPattern.MatchString(id){sum:=sha256.Sum256([]byte(id));id=fmt.Sprintf("acc0%x",sum[:14])}
    if len(id)==32&&strings.HasPrefix(id,"acc0")&&accountIDPattern.MatchString(id){id=id[:8]+"-"+id[8:12]+"-"+id[12:16]+"-"+id[16:20]+"-"+id[20:]}
    if len(id)==36&&strings.HasPrefix(id,"acc0")&&accountIDPattern.MatchString(id){id="janusacc-"+id}
    if len(id)==45&&strings.HasPrefix(id,"janusacc-")&&accountIDPattern.MatchString(id){return "janusacc-"+id[18:]};return id
}
func normalizeAccounts(doc *document){
    for i:=range doc.Accounts{a:=&doc.Accounts[i];if a.CredentialID==""{a.CredentialID=a.ID};a.ID=CanonicalAccountID(a.ID)
        // Older CLI accounts used a provider name as their header namespace.
        // Retain their IDs, but never reuse a password without a host binding.
        if a.Provider!="mysql"&&a.Provider!="postgresql"&&a.Provider!="website"&&a.Provider!=IAMProvider&&a.IAMNamespace==""&&iamNamespacePattern.MatchString(a.Provider)&&strings.HasPrefix(a.Host,"iam."+a.Provider+".")&&a.Name==a.Provider+":"+a.Environment+":"+a.User{
            a.IAMNamespace=a.Provider;a.Provider=IAMProvider;a.Name=iamAccountName(*a);a.IAMNeedsRotation=true
        }
        if a.Provider=="website"{origin,host,port,err:=WebsiteOrigin(a.LoginURL);if err==nil&&origin==a.WebsiteOrigin&&host==a.Host&&port==a.Port{a.LoginURL,_=WebsiteLoginURL(a.LoginURL)}}
    }
    for i:=range doc.Profiles{doc.Profiles[i].AccountID=CanonicalAccountID(doc.Profiles[i].AccountID)}
}
func identityKey(id string)string{parts:=strings.SplitN(strings.TrimPrefix(id,"janusacc-"),":",2);return strings.ReplaceAll(parts[len(parts)-1],"-","")}

func sameCredential(a,b janus.Profile)bool{
    if a.IsNetworkDatabase()||b.IsNetworkDatabase(){return a.IsNetworkDatabase()&&b.IsNetworkDatabase()&&a.Type==b.Type&&a.AccountID==b.AccountID}
    return Target(a)==Target(b)
}

func newAccountID()(string,error){var id [12]byte;_,err:=rand.Read(id[:]);return fmt.Sprintf("janusacc-%x-%x-%x-%x",id[:2],id[2:4],id[4:6],id[6:]),err}
func initialCredentialID(id string)string{sum:=sha256.Sum256([]byte(id));return fmt.Sprintf("account:%x",sum[:16])}

// Account records are public metadata. Keychain items use the opaque stable ID;
// no password, token or DSN is serialized into the registry.
type Account struct {
    ID string `json:"id"`
    Name string `json:"name"`
    Provider string `json:"provider"`
    Host string `json:"host"`
    Port int `json:"port"`
    User string `json:"user"`
    Revision int `json:"revision"`
    IAMNamespace string `json:"iamNamespace,omitempty"`
    IAMNeedsRotation bool `json:"iamNeedsRotation,omitempty"`
    Environment string `json:"environment,omitempty"`
    CredentialID string `json:"credentialId,omitempty"`
    LoginURL string `json:"loginUrl,omitempty"`
    WebsiteOrigin string `json:"websiteOrigin,omitempty"`
    WebsiteState string `json:"websiteState,omitempty"`
    CandidateCredentialID string `json:"candidateCredentialId,omitempty"`
}
func validateAccounts(doc document)error{
    if len(doc.Accounts)>2000{return errors.New("account limit reached")}
    ids:=map[string]Account{};names:=map[string]bool{};all:=map[string]bool{}
    for _,p:=range doc.Profiles{k:=identityKey(p.ID);if all[k]{return errors.New("duplicate device/account ID")};all[k]=true}
    for _,a:=range doc.Accounts{
        if (a.CredentialID!=""&&!accountIDPattern.MatchString(a.CredentialID))||!accountIDPattern.MatchString(a.ID)||(a.Provider!="mysql"&&a.Provider!="postgresql"&&a.Provider!=IAMProvider&&a.Provider!="website")||!hostPattern.MatchString(a.Host)||!(a.Provider=="website"&&validWebsiteUser(a.User)||a.Provider!="website"&&userPattern.MatchString(a.User))||a.Port<1||a.Port>65535||a.Revision<1||strings.TrimSpace(a.Name)==""||len(a.Name)>800||strings.ContainsAny(a.Name,"\x00\r\n\t\x1b"){return errors.New("invalid account metadata")}
        if a.Provider==IAMProvider{if !a.ValidIAMBinding(){return errors.New("invalid IAM account binding")}}else if a.Environment!=""||a.IAMNamespace!=""||a.IAMNeedsRotation{return errors.New("IAM metadata on non-IAM account")}
        if a.Provider=="website"{
            u,urlErr:=url.Parse(a.LoginURL);if urlErr!=nil||u.RawQuery!=""||u.Fragment!=""||a.CandidateCredentialID!=""&&a.CandidateCredentialID==a.CredentialID{return errors.New("invalid website login metadata")}
            origin,host,port,err:=WebsiteOrigin(a.LoginURL);if err!=nil||origin!=a.WebsiteOrigin||host!=a.Host||port!=a.Port||(a.WebsiteState!="unverified"&&a.WebsiteState!="user-confirmed")||a.CandidateCredentialID!=""&&!legacyAccountIDPattern.MatchString(a.CandidateCredentialID){return errors.New("invalid website account binding")}
        }else if a.LoginURL!=""||a.WebsiteOrigin!=""||a.WebsiteState!=""||a.CandidateCredentialID!=""{return errors.New("website metadata on another provider")}
        k:=identityKey(a.ID);if all[k]{return errors.New("duplicate device/account ID")};all[k]=true
        if _,ok:=ids[a.ID];ok||names[strings.ToLower(a.Name)]{return errors.New("duplicate account identity")};ids[a.ID]=a;names[strings.ToLower(a.Name)]=true
    }
    for _,p:=range doc.Profiles{if p.IsNetworkDatabase(){a,ok:=ids[p.AccountID];if !ok||a.Provider!=p.Type||a.Host!=p.Host||a.Port!=p.Port||a.User!=p.User{return errors.New("database account binding mismatch")}}}
    return nil
}
func(s Store)Accounts()([]Account,error){doc,err:=s.readDocument();if doc.Accounts==nil{doc.Accounts=[]Account{}};return doc.Accounts,err}

// PrepareMySQL is inert: authentication must succeed before RegisterMySQL.
func(s Store)PrepareMySQL(user,host string,port int,database,ca string,tlsMode ...string)(janus.Profile,Account,bool,error){
    return s.PrepareDatabase("mysql",user,host,port,database,ca,tlsMode...)
}
func(s Store)PrepareDatabase(provider,user,host string,port int,database,ca string,tlsMode ...string)(janus.Profile,Account,bool,error){
    if provider!="mysql"&&provider!="postgresql"{return janus.Profile{},Account{},false,errors.New("unsupported database engine")}
    doc,err:=s.readDocument();if err!=nil{return janus.Profile{},Account{},false,err}
    host=strings.ToLower(host);a:=Account{Provider:provider,Host:host,Port:port,User:user,Name:user+"@"+host,Revision:1}
    for _,saved:=range doc.Accounts{if saved.Provider==a.Provider&&saved.Host==host&&saved.Port==port&&saved.User==user{a=saved;break}}
    if a.ID==""{a.ID,err=newAccountID();if err!=nil{return janus.Profile{},a,false,err};a.CredentialID=initialCredentialID(a.ID)}
    p:=janus.Profile{Host:host,User:user,Port:port,Database:database,DatabaseCA:ca,AccountID:a.ID,Platform:"database",Type:provider,PersistSeconds:900}
    p.Name=Target(p)
    if len(tlsMode)>0&&tlsMode[0]!="verify"{p.DatabaseTLS=tlsMode[0]}
    if err:=Validate(p);err!=nil{return p,a,false,err}
    var matches int
    for _,saved:=range doc.Profiles{if deviceKey(saved)==deviceKey(p){matches++}}
    if matches>1{return p,a,false,errors.New("conflicting saved database devices for this login; check TLS and credential settings and connect by device ID")}
    for _,saved:=range doc.Profiles{if deviceKey(saved)==deviceKey(p){
        if saved.AccountID!=a.ID{return p,a,false,errors.New("database account binding changed")}
        saved.Database=database
        if p.DatabaseTLS=="auto"&&ca==""{return saved,a,false,nil}
        if saved.DatabaseCA!=ca||saved.DatabaseTLS!=p.DatabaseTLS{return p,a,false,errors.New("saved TLS configuration differs; use the saved device")}
        return saved,a,false,nil
    }}
    var id [16]byte;if _,err:=rand.Read(id[:]);err!=nil{return p,a,false,err};id[6]=(id[6]&15)|64;id[8]=(id[8]&63)|128
    p.ID=fmt.Sprintf("database:%x-%x-%x-%x-%x",id[:4],id[4:6],id[6:8],id[8:10],id[10:]);return p,a,true,nil
}
func(s Store)RegisterMySQL(p janus.Profile,a Account)(janus.Profile,error){
    if !p.IsMySQL(){return p,errors.New("not a MySQL device")}
    return s.RegisterDatabase(p,a)
}
func(s Store)RegisterDatabase(p janus.Profile,a Account)(janus.Profile,error){
    if !p.IsNetworkDatabase()||p.Type!=a.Provider||p.AccountID!=a.ID||Target(p)!=fmt.Sprintf("%s@%s:%d",a.User,a.Host,a.Port){return p,errors.New("database account binding mismatch")};if err:=Validate(p);err!=nil{return p,err}
    unlock,err:=s.Lock("registry");if err!=nil{return p,err};defer unlock()
    doc,err:=s.readDocument();if err!=nil{return p,err}
    names:=map[string]bool{}
    for _,row:=range doc.Profiles{if row.ID==p.ID||deviceKey(row)==deviceKey(p){return p,errors.New("device already registered; select it again")};names[strings.ToLower(row.Name)]=true}
    for _,alias:=range doc.DatabaseAliases{names[strings.ToLower(alias.Name)]=true}
    if len(doc.Profiles)>=2000{return p,errors.New("device limit reached")}
    found:=false;accountNames:=map[string]bool{}
    for _,row:=range doc.Accounts{accountNames[strings.ToLower(row.Name)]=true;if row.ID==a.ID{if row!=a{return p,errors.New("account changed during authentication")};found=true}else if row.Provider==a.Provider&&row.Host==a.Host&&row.Port==a.Port&&row.User==a.User{return p,errors.New("account registered concurrently; retry")}}
    if !found{base:=a.Name;for n:=2;accountNames[strings.ToLower(a.Name)];n++{a.Name=fmt.Sprintf("%s (%d)",base,n)};doc.Accounts=append(doc.Accounts,a)}
    base:=p.Name;for n:=2;names[strings.ToLower(p.Name)];n++{p.Name=fmt.Sprintf("%s (%d)",base,n)}
    doc.Profiles=append(doc.Profiles,p.DeviceRecord());return p,s.saveDocument(doc)
}

// Persist only the transport approved for this exact device, after authentication.
func(s Store)SaveMySQLTransport(before janus.Profile,account Account,mode,pin string)(janus.Profile,error){
    if !before.IsMySQL(){return before,errors.New("not a MySQL device")}
    return s.SaveDatabaseTransport(before,account,mode,pin)
}
func(s Store)SaveDatabaseTransport(before janus.Profile,account Account,mode,pin string)(janus.Profile,error){
    after:=before;after.DatabaseTLS=mode;after.DatabaseTLSPin=pin
    if !before.IsNetworkDatabase()||before.Type!=account.Provider||before.AccountID!=account.ID||before.DatabaseCA!=""||(before.DatabaseTLS!="auto"&&before.DatabaseTLS!="disabled")||(mode!="auto"&&mode!="disabled")||(before.DatabaseTLSPin!=""&&pin==""){return before,errors.New("invalid database transport change")}
    if err:=Validate(after);err!=nil{return before,err}
    unlock,err:=s.Lock("registry");if err!=nil{return before,err};defer unlock()
    doc,err:=s.readDocument();if err!=nil{return before,err}
    for _,a:=range doc.Accounts{if a==account{
        for i,p:=range doc.Profiles{if p.DeviceRecord()==before.DeviceRecord(){
            doc.Profiles[i].DatabaseTLS=mode;doc.Profiles[i].DatabaseTLSPin=pin
            return after,s.saveDocument(doc)
        }}
    }}
    return before,errors.New("database or account changed during authentication")
}

func(s Store)ReplaceAccount(before,after Account)error{
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock();doc,err:=s.readDocument();if err!=nil{return err}
    for i,a:=range doc.Accounts{if a.ID==before.ID{if a!=before||after.ID!=before.ID||after.Host!=before.Host||after.Port!=before.Port||after.User!=before.User||after.Provider!=before.Provider||after.Environment!=before.Environment||after.IAMNamespace!=before.IAMNamespace||after.IAMNeedsRotation||before.IAMNeedsRotation&&after.CredentialID==before.CredentialID||after.LoginURL!=before.LoginURL||after.WebsiteOrigin!=before.WebsiteOrigin||after.Revision!=before.Revision+1{return errors.New("account changed during verification")};doc.Accounts[i]=after;return s.saveDocument(doc)}}
    return errors.New("account was removed")
}
// AccountReferencedError retains every referencing device for actionable CLI output.
type AccountReferencedError struct{Kind string;Devices []janus.Profile}
func(e *AccountReferencedError)Error()string{
    var text strings.Builder
    fmt.Fprintf(&text,"Removal failed: the selected %s account is still referenced by devices.\n\nDevices referencing this account:\n",e.Kind)
    for _,p:=range e.Devices{fmt.Fprintf(&text,"  %s • %s\n",p.ID,p.Name)}
    text.WriteString("\nTo remove this account, first remove the device records listed above.\nAlternatively, select these devices and the account in the same batch;\ndevices will be removed before accounts.")
    return text.String()
}
func(s Store)RemoveAccount(id string,remove func(Account)error)error{
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock();doc,err:=s.readDocument();if err!=nil{return err}
    kind:="saved";for _,a:=range doc.Accounts{if a.ID==id{kind=a.Provider;if kind=="mysql"{kind="MySQL"};if kind=="postgresql"{kind="PostgreSQL"};break}}
    references:=[]janus.Profile{};for _,p:=range doc.Profiles{if p.AccountID==id{references=append(references,p)}}
    if len(references)>0{return &AccountReferencedError{Kind:kind,Devices:references}}
    for i,a:=range doc.Accounts{if a.ID==id{if err:=remove(a);err!=nil{return err};doc.Accounts=append(doc.Accounts[:i],doc.Accounts[i+1:]...);return s.saveDocument(doc)}};return errors.New("unknown account")
}
func(s Store)Account(id string)(Account,error){rows,err:=s.Accounts();if err!=nil{return Account{},err};for _,a:=range rows{if a.ID==CanonicalAccountID(id)||strings.EqualFold(a.Name,id){return a,nil}};return Account{},errors.New("unknown account")}

const IAMProvider="iam"
var iamNamespacePattern=regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
var iamEnvironmentPattern=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$")

func(a Account)ValidIAMBinding()bool{
    if a.Provider!=IAMProvider||a.Port!=443||!iamNamespacePattern.MatchString(a.IAMNamespace)||!iamEnvironmentPattern.MatchString(a.Environment)||!userPattern.MatchString(a.User){return false}
    if !hostPattern.MatchString(a.Host)||!strings.Contains(a.Host,".")||strings.Contains(a.Host,":"){return false}
    origin,err:=WebsiteDomain(a.Host)
    return err==nil&&origin=="https://"+a.Host
}
func iamAccountName(a Account)string{return "iam:"+a.Host+":"+a.Environment+":"+a.User}
func sameIAMAccount(a,b Account)bool{return b.Provider==IAMProvider&&a.Host==b.Host&&a.Environment==b.Environment&&a.User==b.User}
func(s Store)PrepareCLIAccount(user,environment,host,namespace string)(Account,error){
    id,err:=newAccountID();if err!=nil{return Account{},err}
    a:=Account{ID:id,CredentialID:initialCredentialID(id),Provider:IAMProvider,Host:strings.ToLower(host),Port:443,User:user,Environment:environment,IAMNamespace:strings.ToLower(namespace),Revision:1}
    if !a.ValidIAMBinding(){return Account{},errors.New("invalid IAM host, environment, header namespace or username")}
    a.Name=iamAccountName(a)
    if err:=validateAccounts(document{Accounts:[]Account{a}});err!=nil{return Account{},err}
    rows,err:=s.Accounts();if err!=nil{return Account{},err};for _,row:=range rows{if sameIAMAccount(a,row){return Account{},errors.New("CLI provider account already exists")}};return a,nil
}
func(s Store)RegisterCLIAccount(a Account)error{
    if !a.ValidIAMBinding()||a.IAMNeedsRotation{return errors.New("invalid IAM account")}
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock();doc,err:=s.readDocument();if err!=nil{return err}
    for _,row:=range doc.Accounts{if sameIAMAccount(a,row){return errors.New("CLI provider account registered concurrently")}}
    doc.Accounts=append(doc.Accounts,a);return s.saveDocument(doc)
}
