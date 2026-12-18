// Profile identity and credential keys follow Janus Confidential's SSH registry.
package store

import (
    "context"
    "crypto/rand"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "sort"
    "strings"
    "syscall"
    "golang.org/x/sys/unix"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)
var userPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
var mysqlPinPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var idPattern = regexp.MustCompile(`^(terminal|agent|database):[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Store struct { Root string }
type document struct {
    DatabaseAliases []databaseAlias `json:"databaseAliases,omitempty"`
    Schema int `json:"schemaVersion"`
    Profiles []janus.Profile `json:"profiles"`
    Accounts []Account `json:"accounts,omitempty"`
}

func Default() (Store, error) {
    home, err := os.UserHomeDir()
    if err != nil { return Store{}, err }
    return Store{Root: filepath.Join(home, ".janus", "base")}, nil
}

func Validate(p janus.Profile) error {
    if p.CredentialSlot!="" && !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(p.CredentialSlot) { return errors.New("invalid credential slot") }
    if !hostPattern.MatchString(p.Host) || !userPattern.MatchString(p.User) || p.Port < 1 || p.Port > 65535 { if p.IsNetworkDatabase(){return errors.New("invalid database user, host or port")};return errors.New("invalid SSH user, host or port") }
    if !p.IsAgent() && !p.IsNetworkDatabase() && (p.DevicePlatform()!="terminal" || p.DeviceType()!="ssh") { return errors.New("unsupported device platform/type") }
    if p.IsNetworkDatabase(){
        if p.IsPostgreSQL()&&(len(p.Database)>63||strings.IndexFunc(p.Database,func(c rune)bool{return c<32||c==127})>=0){return errors.New("invalid PostgreSQL database name")}
        if p.DatabaseTLS!=""&&p.DatabaseTLS!="auto"&&p.DatabaseTLS!="verify"&&p.DatabaseTLS!="disabled"{return errors.New("invalid database TLS mode")};if p.DatabaseTLS=="disabled"&&p.DatabaseCA!=""{return errors.New("CA cannot be used with disabled TLS")}
        if p.DatabaseTLSPin!=""&&(p.DatabaseTLS!="auto"||p.DatabaseCA!=""||!mysqlPinPattern.MatchString(p.DatabaseTLSPin)){return errors.New("invalid database TLS fingerprint")}
        if !accountIDPattern.MatchString(p.AccountID)||len(p.Database)>64||strings.ContainsAny(p.Database,"\x00\r\n")||len(p.DatabaseCA)>65536{return errors.New("invalid database account or target")}
    }else if p.AccountID!=""||p.Database!=""||p.DatabaseCA!=""||p.DatabaseTLS!=""||p.DatabaseTLSPin!=""{return errors.New("database metadata on non-database device")}
    if p.AgentTransport!="" && (!p.IsAgent() || (p.AgentTransport!="subsystem" && p.AgentTransport!="stdio")) { return errors.New("invalid agent transport") }
    if p.InstanceName!="" && (!p.IsAgent() || !janus.ValidAgentType(p.InstanceName)) { return errors.New("invalid named agent instance") }
    if len(p.InstanceID)>256 || strings.ContainsAny(p.InstanceID,"\x00\r\n\t\x1b") { return errors.New("invalid agent instance ID") }
    if len(p.LastSession)>1024 || strings.ContainsAny(p.LastSession,"\x00\r\n\x1b") { return errors.New("invalid agent session") }
    if p.ID != "" && !idPattern.MatchString(p.ID) { return errors.New("invalid device ID") }
    if err := ValidateDeviceName(p.Name); err != nil { return err }
    if p.PersistSeconds < 0 || p.PersistSeconds > 86400 { return errors.New("invalid master persistence") }
    return nil
}

func ValidateDeviceName(name string) error {
    if strings.TrimSpace(name) == "" || len(name) > 800 { return errors.New("invalid device name") }
    for _, r := range name { if r < 32 || r == 127 { return errors.New("invalid device name") } }
    return nil
}

func SecureDir(path string) error {
    // Check the immediate namespace owner before creating children: in the
    // default layout this rejects a redirected ~/.janus or base directory.
    parent, err := os.Lstat(filepath.Dir(path))
    if err == nil {
        stat, ok := parent.Sys().(*syscall.Stat_t)
        if !ok || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 || (parent.Mode().Perm()&0022 != 0 && parent.Mode()&os.ModeSticky == 0) || (stat.Uid != uint32(os.Getuid()) && stat.Uid != 0) { return fmt.Errorf("unsafe Janus Confidential CLI parent directory: %s", filepath.Dir(path)) }
    } else if !errors.Is(err, os.ErrNotExist) { return err }
    // Require private, real directories; never chmod an existing symlink target.
    if err := os.MkdirAll(path, 0700); err != nil { return err }
    info, err := os.Lstat(path)
    if err != nil { return err }
    stat, ok := info.Sys().(*syscall.Stat_t)
    if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || stat.Uid != uint32(os.Getuid()) { return fmt.Errorf("unsafe Janus Confidential CLI directory: %s (must be owned by you with mode 0700)", path) }
    return nil
}

func (s Store) Lock(name string) (func(), error) {
    if err := SecureDir(s.Root); err != nil { return nil, err }
    if strings.ContainsAny(name, `/\\`) { return nil, errors.New("invalid lock name") }
    fd, err := syscall.Open(filepath.Join(s.Root, name+".lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
    if err != nil { return nil, err }
    file := os.NewFile(uintptr(fd), name)
    info, err := file.Stat()
    if err != nil { file.Close(); return nil, err }
    stat := info.Sys().(*syscall.Stat_t)
    if !info.Mode().IsRegular() || stat.Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 { file.Close(); return nil, errors.New("unsafe lock file") }
    if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil { file.Close(); return nil, err }
    return func() { syscall.Flock(fd, syscall.LOCK_UN); file.Close() }, nil
}

func (s Store) readDocument() (document, error) {
    path := filepath.Join(s.Root, "devices.json")
    fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|unix.O_CLOEXEC, 0)
    if errors.Is(err, os.ErrNotExist) { return document{Schema:1,Profiles:[]janus.Profile{}}, nil }
    if err != nil { return document{}, err }
    f := os.NewFile(uintptr(fd), path); defer f.Close()
    info, err := f.Stat()
    if err != nil { return document{}, err }
    if !info.Mode().IsRegular() || info.Size() > 2<<20 || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) { return document{}, errors.New("unsafe device registry") }
    var doc document
    dec := json.NewDecoder(io.LimitReader(f, 2<<20)); dec.DisallowUnknownFields()
    if err := dec.Decode(&doc); err != nil { return document{}, fmt.Errorf("invalid device registry: %w", err) }
    var extra any
    if err := dec.Decode(&extra); err != io.EOF { return document{}, errors.New("trailing registry content") }
    if doc.Schema != 1 || len(doc.Profiles) > 2000 { return document{}, errors.New("unsupported device registry") }
    normalizeAccounts(&doc)
    ids, names, targets := map[string]bool{}, map[string]bool{}, map[string]bool{}
    for _, p := range doc.Profiles {
        if err := Validate(p); err != nil { return document{}, err }
        key:=deviceKey(p)
        if p.IsNetworkDatabase()&&p.Database!=""{key+=":legacy:"+p.Database}
        if p.ID == "" || ids[p.ID] || names[strings.ToLower(p.Name)] || targets[key] { return document{}, errors.New("duplicate or empty device identity") }
        ids[p.ID] = true; names[strings.ToLower(p.Name)] = true; targets[key] = true
    }
    if doc.Profiles == nil { doc.Profiles = []janus.Profile{} }
    if err:=validateAccounts(doc);err!=nil{return document{},err}
    if err:=validateDatabaseAliases(doc);err!=nil{return document{},err}
    normalizeDatabaseDevices(&doc)
    return doc, nil
}

func Target(p janus.Profile) string { return fmt.Sprintf("%s@%s:%d", p.User, strings.ToLower(p.Host), p.Port) }

func (s Store) List() ([]janus.Profile,error){
    doc,err:=s.readDocument();if err!=nil{return nil,err}
    sort.SliceStable(doc.Profiles,func(i,j int)bool{return janus.PlatformOrder(doc.Profiles[i].DevicePlatform())<janus.PlatformOrder(doc.Profiles[j].DevicePlatform())})
    return doc.Profiles,nil
}

func (s Store) Save(profiles []janus.Profile) error {
    doc,err:=s.readDocument();if err!=nil{return err};doc.Profiles=profiles
    return s.saveDocument(doc)
}
func(s Store)saveDocument(doc document)error{
    normalizeAccounts(&doc)
    normalizeDatabaseDevices(&doc)
    if len(doc.DatabaseAliases)>0{
        keep:=map[string]bool{}
        for _,p:=range doc.Profiles{keep[p.ID]=true}
        retained:=doc.DatabaseAliases[:0]
        for _,alias:=range doc.DatabaseAliases{if keep[alias.DeviceID]{retained=append(retained,alias)}}
        doc.DatabaseAliases=retained
        if err:=validateDatabaseAliases(doc);err!=nil{return err}
    }
    if err:=validateAccounts(doc);err!=nil{return err}
    if err := SecureDir(s.Root); err != nil { return err }
    data, err := json.MarshalIndent(doc, "", "  ")
    if err != nil { return err }
    if len(data)+1>2<<20{return errors.New("device registry exceeds 2 MiB")}
    tmp, err := os.CreateTemp(s.Root, ".devices-")
    if err != nil { return err }
    defer os.Remove(tmp.Name())
    if _, err = tmp.Write(append(data, '\n')); err == nil { err = tmp.Sync() }
    closeErr := tmp.Close(); if err != nil { return err }; if closeErr != nil { return closeErr }
    if err := os.Rename(tmp.Name(), filepath.Join(s.Root, "devices.json")); err != nil { return err }
    dir, err := os.Open(s.Root); if err != nil { return err }; defer dir.Close(); return dir.Sync()
}

func deviceKey(p janus.Profile) string { if p.IsNetworkDatabase(){return "database:"+p.Type+":"+Target(p)};return p.DevicePlatform()+":"+p.DeviceType()+":"+Target(p)+":"+p.InstanceName }

func (s Store) Add(user, host string, port int) (janus.Profile, bool, error) { return s.add(user,host,port,"","") }
func (s Store) AddAgent(user, host string, port int, transport string) (janus.Profile, bool, error) {
    return s.AddAgentType(user,host,port,transport,"pi")
}
func (s Store) AddAgentType(user,host string,port int,transport,kind string)(janus.Profile,bool,error){
    if !janus.ValidAgentType(kind){return janus.Profile{},false,errors.New("agent type must match [a-z][a-z0-9-]{0,31}")}
    if transport==""{transport="subsystem"};return s.add(user,host,port,transport,kind)
}
func (s Store) add(user, host string, port int, transport,kind string) (janus.Profile, bool, error) {
    unlock, err := s.Lock("registry"); if err != nil { return janus.Profile{}, false, err }; defer unlock()
    doc,err:=s.readDocument();if err!=nil{return janus.Profile{},false,err}
    p,fresh,err:=prepareTransport(doc,user,host,port,transport,kind,"")
    if err!=nil{return p,false,err}
    if fresh{doc.Profiles=append(doc.Profiles,p)}else if p.IsAgent()&&(p.AgentTransport!=transport||p.Platform!="a2x"||p.Type!=kind){
        p.AgentTransport=transport;p.Platform="a2x";p.Type=kind
        for i,row:=range doc.Profiles{if row.ID==p.ID{doc.Profiles[i]=p;break}}
    }else{return p,false,nil}
    return p,fresh,s.saveDocument(doc)
}

// PrepareSSH reserves no registry entry while OpenSSH authenticates. The new
// terminal ID also identifies its private control socket after registration.
func(s Store)PrepareSSH(user,host string,port int)(janus.Profile,bool,error){
    doc,err:=s.readDocument();if err!=nil{return janus.Profile{},false,err}
    return prepareTransport(doc,user,host,port,"","","")
}

func(s Store)RegisterAuthenticatedSSH(ctx context.Context,p janus.Profile)(janus.Profile,error){
    if !strings.HasPrefix(p.ID,"terminal:")||p.DevicePlatform()!="terminal"||p.DeviceType()!="ssh"{return p,errors.New("invalid pending SSH device")}
    if err:=ctx.Err();err!=nil{return p,err}
    unlock,err:=s.Lock("registry");if err!=nil{return p,err};defer unlock()
    doc,err:=s.readDocument();if err!=nil{return p,err}
    current,fresh,err:=prepareTransport(doc,p.User,p.Host,p.Port,"","",p.ID);if err!=nil{return p,err}
    if !fresh{return p,errors.New("SSH device registered during authentication; reconnect using the saved device")}
    if current.CredentialSlot!=p.CredentialSlot{return p,errors.New("SSH credential changed during authentication; retry")}
    if err:=ctx.Err();err!=nil{return p,err}
    doc.Profiles=append(doc.Profiles,current)
    return current,s.saveDocument(doc)
}

func prepareTransport(doc document,user,host string,port int,transport,kind,id string)(janus.Profile,bool,error){
    p := janus.Profile{ID:id,Host: strings.ToLower(host), User: user, Port: port, Name: user+"@"+strings.ToLower(host), PersistSeconds: 7200}
    if transport!="" {p.Platform="a2x";p.Type=kind;p.AgentTransport=transport}
    if err := Validate(p); err != nil { return p, false, err }
    names := map[string]bool{}
    for _,alias:=range doc.DatabaseAliases{names[strings.ToLower(alias.Name)]=true}
    for _, existing := range doc.Profiles {
        if existing.ID==id{return p,false,errors.New("device ID already registered")}
        if !existing.IsNetworkDatabase() && Target(existing)==Target(p){p.CredentialSlot=existing.CredentialSlot}
        if deviceKey(existing) == deviceKey(p) {
            return existing, false, nil
        }
        names[strings.ToLower(existing.Name)] = true
    }
    if len(doc.Profiles) >= 2000 { return p, false, errors.New("device limit reached") }
    if names[strings.ToLower(p.Name)] { p.Name += fmt.Sprintf(":%d", port) }
    base := p.Name
    for n := 2; names[strings.ToLower(p.Name)]; n++ { p.Name = fmt.Sprintf("%s (%d)", base, n) }
    if id!=""{return p,true,nil}
    var uuid [16]byte
    if _, err := rand.Read(uuid[:]); err != nil { return p, false, err }
    uuid[6] = (uuid[6]&15)|64; uuid[8] = (uuid[8]&63)|128
    p.ID = fmt.Sprintf("terminal:%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
    if p.IsAgent() { p.ID=strings.Replace(p.ID,"terminal:","agent:",1) }
    return p, true, nil
}

func (s Store) Get(id string) (janus.Profile, error) {
    doc, err := s.readDocument(); if err != nil { return janus.Profile{}, err }
    for _,alias:=range doc.DatabaseAliases{if alias.ID==id{id=alias.DeviceID;break}}
    for _, p := range doc.Profiles { if p.ID == id { return p.DeviceRecord(), nil } }
    return janus.Profile{}, errors.New("device was removed; refresh the selector")
}

func (s Store) Rename(id, name string) error {
    unlock, err := s.Lock("registry"); if err != nil { return err }; defer unlock()
    return s.RenameLocked(id, name)
}

// RenameLocked lets the CLI check names across registries under the same
// registry lock. The caller must hold s.Lock("registry").
func (s Store) RenameLocked(id, name string) error {
    rows, err := s.List(); if err != nil { return err }
    found := false
    for i, p := range rows {
        if p.ID != id && strings.EqualFold(p.Name, name) { return fmt.Errorf("device name already exists: %s", name) }
        if p.ID == id { p.Name = name; if err := Validate(p); err != nil { return err }; rows[i] = p; found = true }
    }
    if !found { return errors.New("device no longer exists") }
    return s.Save(rows)
}

// RemovePostgres removes the selected Keychain item only when the last
// device referencing it is removed. Cancellation keeps both records.
func(s Store)RemovePostgres(id string,remove func(Account)error)error{
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock()
    doc,err:=s.readDocument();if err!=nil{return err}
    for i,p:=range doc.Profiles{
        if p.ID!=id||!p.IsPostgreSQL(){continue}
        doc.Profiles=append(doc.Profiles[:i],doc.Profiles[i+1:]...)
        for _,other:=range doc.Profiles{if other.AccountID==p.AccountID{return s.saveDocument(doc)}}
        for j,a:=range doc.Accounts{
            if a.ID!=p.AccountID{continue}
            if err:=remove(a);err!=nil{return err}
            doc.Accounts=append(doc.Accounts[:j],doc.Accounts[j+1:]...)
            return s.saveDocument(doc)
        }
    }
    return errors.New("PostgreSQL device no longer exists")
}

// Remove holds the registry lock through credential deletion. A failed deletion
// leaves the profile for retry. It deliberately never invokes runtime disconnect.
func (s Store) Remove(id string, deleteCredential func(janus.Profile) error) error {
    unlock, err := s.Lock("registry"); if err != nil { return err }; defer unlock()
    rows, err := s.List(); if err != nil { return err }
    for i, p := range rows {
        if p.ID != id { continue }
        if p.IsPostgreSQL(){return errors.New("PostgreSQL removal requires device credential handling")}
        shared:=false
        for _,other:=range rows{if other.ID!=p.ID && sameCredential(other,p){shared=true;break}}
        if !shared && !p.IsNetworkDatabase() {if err := deleteCredential(p); err != nil { return err }}
        if err := s.Save(append(rows[:i], rows[i+1:]...)); err != nil { return fmt.Errorf("credential deleted but device record could not be removed; retry remove: %w", err) }
        return nil
    }
    return errors.New("device no longer exists")
}

func (s Store) SetSession(id, session string) error {
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock()
    rows,err:=s.List();if err!=nil{return err}
    for i,p:=range rows {if p.ID==id {if !p.IsAgent(){return errors.New("not an agent device")};p.LastSession=session;if err:=Validate(p);err!=nil{return err};rows[i]=p;return s.Save(rows)}}
    return errors.New("device no longer exists")
}

// Bind only after authenticated agent.info. A changed server identity requires
// explicit owner intervention rather than silently moving existing delegations.
func (s Store) BindAgentInstance(id,instance string)error{return s.BindAgentIdentity(id,instance,"")}
func (s Store) BindAgentIdentity(id,instance,kind string)error{
    if kind!=""&&!janus.ValidAgentType(kind){return errors.New("unsupported agent.info.type")}
    if instance==""{return errors.New("agent.info did not provide instanceId")}
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock()
    rows,err:=s.List();if err!=nil{return err}
    for i,p:=range rows{if p.ID==id{
        if !p.IsAgent(){return errors.New("not an Agenux device")}
        if p.InstanceID!=""&&p.InstanceID!=instance{return errors.New("Agenux instance identity changed; owner review required")}
        p.Type=p.DeviceType();if kind!=""{p.Type=kind};p.Platform="a2x";p.InstanceID=instance
        for _,other:=range rows{if other.ID!=p.ID&&deviceKey(other)==deviceKey(p){return errors.New("agent type migration conflicts with another device")}}
        if err:=Validate(p);err!=nil{return err};rows[i]=p;return s.Save(rows)
    }}
    return errors.New("device no longer exists")
}
