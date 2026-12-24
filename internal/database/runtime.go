package database

import (
    "bufio"
    "bytes"
    "context"
    "crypto/rand"
    "database/sql"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "sync"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type Runtime struct{Store store.Store;Namespace string}
type Startup struct{Input string `json:"input,omitempty"`;SelectDatabase bool `json:"selectDatabase,omitempty"`;ImplicitPostgres bool `json:"implicitPostgres,omitempty"`;Profile janus.Profile `json:"profile"`;Account store.Account `json:"account"`;Pending bool `json:"pending"`;Enroll bool `json:"enroll"`;Socket string `json:"socket"`;UpgradeTLS bool `json:"upgradeTLS,omitempty"`}
type Client struct{conn net.Conn;decoder *json.Decoder;mu sync.Mutex}
func Dial(ctx context.Context,path string)(*Client,error){
    parent,err:=os.Lstat(filepath.Dir(path));if err!=nil{return nil,err};stat,ok:=parent.Sys().(*syscall.Stat_t);if !ok||!parent.IsDir()||parent.Mode().Perm()&0077!=0||stat.Uid!=uint32(os.Getuid()){return nil,errors.New("unsafe database socket directory")}
    info,err:=os.Lstat(path);if err!=nil{return nil,err};if info.Mode()&os.ModeSocket==0||info.Mode().Perm()&0077!=0{return nil,errors.New("unsafe database socket")}
    conn,err:=(&net.Dialer{Timeout:time.Second}).DialContext(ctx,"unix",path);if err!=nil{return nil,err}
    if !sameUser(conn.(*net.UnixConn)){conn.Close();return nil,errors.New("database owner identity mismatch")}
    return &Client{conn:conn,decoder:json.NewDecoder(conn)},nil
}
func(c *Client)Close(){c.conn.Close()}
func(c *Client)Call(ctx context.Context,q Request)(Response,error){
    c.mu.Lock();defer c.mu.Unlock();q.ID="request"
    deadline:=time.Now().Add(65*time.Second);if d,ok:=ctx.Deadline();ok&&d.Before(deadline){deadline=d};c.conn.SetDeadline(deadline)
    stopped:=make(chan struct{});finished:=make(chan struct{});go func(){defer close(finished);select{case <-ctx.Done():c.conn.SetDeadline(time.Now());case <-stopped:}}();defer func(){close(stopped);<-finished}()
    if err:=json.NewEncoder(c.conn).Encode(q);err!=nil{return Response{},errors.New("database owner disconnected; operation was not retried")}
    var response Response;if err:=c.decoder.Decode(&response);err!=nil{return response,errors.New("database owner response lost; operation outcome may be unknown")}
    if response.ID!=q.ID{return response,errors.New("invalid owner response")};if response.Error!=""{return response,errors.New(response.Error)};return response,nil
}
func(r Runtime)directory(p janus.Profile)string{return filepath.Join(r.Store.Root,p.Type)}
func(r Runtime)sockets(p janus.Profile)([]string,error){if !p.IsNetworkDatabase(){return nil,errors.New("unsupported database engine")};return filepath.Glob(filepath.Join(r.directory(p),"*.sock"))}
func(r Runtime)Find(ctx context.Context,p janus.Profile)(string,error){
    paths,err:=r.sockets(p);if err!=nil{return "",err}
    for _,path:=range paths{c,err:=Dial(ctx,path);if err!=nil{continue};reply,err:=c.Call(ctx,Request{Method:"status"});c.Close();if err==nil&&reply.Accepting&&reply.DeviceID==p.ID&&reply.Binding==Binding(p){return path,nil}}
    return "",nil
}
func Binding(p janus.Profile)string{if p.IsMySQL(){p=p.DeviceRecord()};p.Name="";b,_:=json.Marshal(p);return string(b)}
// A device can have several PostgreSQL owners. Match all immutable fields,
// including the credential account and transport, before using a database.
func(r Runtime)ActivePostgres(ctx context.Context,p janus.Profile)([]string,error){
    if !p.IsPostgreSQL(){return nil,errors.New("expected PostgreSQL device")}
    paths,err:=r.sockets(p);if err!=nil{return nil,err}
    var names []string
    seen:=map[string]bool{}
    for _,path:=range paths{
        c,err:=Dial(ctx,path);if err!=nil{continue}
        reply,err:=c.Call(ctx,Request{Method:"status"});c.Close()
        if err!=nil||!reply.Accepting||reply.DeviceID!=p.ID{continue}
        var owner janus.Profile
        if json.Unmarshal([]byte(reply.Binding),&owner)!=nil||owner.Database==""||seen[owner.Database]{continue}
        p.Database=owner.Database
        if reply.Binding!=Binding(p)||store.Validate(p)!=nil{continue}
        names=append(names,p.Database);seen[p.Database]=true
    }
    return names,nil
}
func(r Runtime)Connected(ctx context.Context,p janus.Profile)(bool,error){
    if p.IsPostgreSQL(){names,err:=r.ActivePostgres(ctx,p);return len(names)>0,err}
    path,err:=r.Find(ctx,p);return path!="",err
}
func(r Runtime)Disconnect(ctx context.Context,p janus.Profile)error{
    paths,err:=r.sockets(p);if err!=nil{return err}
    for _,path:=range paths{c,err:=Dial(ctx,path);if err!=nil{continue};reply,err:=c.Call(ctx,Request{Method:"status"});if err==nil&&reply.DeviceID==p.ID{_,err=c.Call(ctx,Request{Method:"disconnect"})};c.Close();if err!=nil{return err}}
    return nil
}
func(r Runtime)Ensure(ctx context.Context,profile *janus.Profile,a store.Account,pending,upgradeTLS bool)(string,error){
    implicit:=profile.IsPostgreSQL()&&profile.Database==""
    if implicit{profile.Database=profile.User}
    return r.EnsureSpawn(ctx,profile,a,pending,upgradeTLS,implicit)
}
func(r Runtime)EnsureSpawn(ctx context.Context,profile *janus.Profile,a store.Account,pending,upgradeTLS,implicitPostgres bool)(string,error){
    return r.ensure(ctx,profile,a,pending,upgradeTLS,implicitPostgres,nil)
}
func(r Runtime)ensure(ctx context.Context,profile *janus.Profile,a store.Account,pending,upgradeTLS,implicitPostgres bool,pick PostgresPicker)(string,error){
    p:=*profile
    if !p.IsNetworkDatabase()||p.Type!=a.Provider{return "",errors.New("database account binding mismatch")}
    if p.IsPostgreSQL()&&p.Database==""{return "",errors.New("expected PostgreSQL database")}
    if err:=store.Validate(p);err!=nil{return "",err}
    lock:=p.Type+"-owner"
    if p.IsPostgreSQL()&&!pending{lock+="-"+p.ID}
    unlock,err:=r.Store.Lock(lock);if err!=nil{return "",err};defer unlock()
    if !pending{
        current,err:=r.Store.Get(p.ID);if err!=nil||current!=p.DeviceRecord(){return "",errors.New("database target changed; select again")}
        if !upgradeTLS&&pick==nil{path,err:=r.Find(ctx,p);if err!=nil||path!=""{return path,err}}
    }
    if err:=store.SecureDir(r.directory(p));err!=nil{return "",err}
    var token [12]byte;if _,err:=rand.Read(token[:]);err!=nil{return "",err}
    path:=filepath.Join(r.directory(p),hex.EncodeToString(token[:])+".sock");if len(path)>100{return "",errors.New("database data directory is too long for a Unix socket")}
    accounts,err:=r.Store.Accounts();if err!=nil{return "",err};enroll:=true;for _,saved:=range accounts{if saved.ID==a.ID{enroll=false}}
    mode:=credentialinput.Mode(ctx)
    if enroll&&mode==credentialinput.Unavailable{return "",credentialinput.ErrUnavailable}
    input,_:=json.Marshal(Startup{Input:mode,SelectDatabase:pick!=nil,ImplicitPostgres:implicitPostgres,Profile:p,Account:a,Pending:pending,Enroll:enroll,Socket:path,UpgradeTLS:upgradeTLS})
    executable,err:=os.Executable();if err!=nil{return "",err}
    cmd:=exec.Command(executable,"__"+p.Type+"-owner")
    if p.IsPostgreSQL(){for _,entry:=range os.Environ(){if !strings.HasPrefix(entry,"PG"){cmd.Env=append(cmd.Env,entry)}}}
    var selection io.WriteCloser
    if pick!=nil{
        selection,err=cmd.StdinPipe();if err!=nil{return "",err};defer selection.Close()
    }else{cmd.Stdin=bytes.NewReader(input)}
    // Keep the controlling terminal only through password and transport
    // confirmation. stdin remains the private startup/selection protocol.
    cmd.Stderr=os.Stderr;cmd.SysProcAttr=&syscall.SysProcAttr{Setsid:mode!=credentialinput.TTY}
    ready,err:=cmd.StdoutPipe();if err!=nil{return "",err}
    if err:=cmd.Start();err!=nil{return "",err}
    result:=make(chan string,2)
    go func(){
        defer cmd.Wait();defer close(result)
        scanner:=bufio.NewScanner(ready);scanner.Buffer(make([]byte,4096),deviceprofile.MaxSize)
        if scanner.Scan(){
            line:=scanner.Text();result<-line
            if selection!=nil&&strings.HasPrefix(line,"databases ")&&scanner.Scan(){result<-scanner.Text()}
        }
    }()
    if selection!=nil{
        if _,err:=selection.Write(append(input,'\n'));err!=nil{_ = cmd.Process.Kill();return "",err}
    }
    timeout:=210*time.Second
    if mode!=credentialinput.Unavailable{timeout+=keychainUnlockBudget}
    if p.DatabaseTLS=="auto"||upgradeTLS{timeout+=270*time.Second}
    select{
    case line:=<-result:
        if pick!=nil&&strings.HasPrefix(line,"databases "){
            var names []string
            if json.Unmarshal([]byte(strings.TrimPrefix(line,"databases ")),&names)!=nil{_ = cmd.Process.Kill();return "",errors.New(catalogFailure)}
            choice,cancel:=context.WithTimeout(ctx,timeout)
            i,err:=pick(choice,names);cancel()
            if err!=nil{return "",err}
            if i<0||i>=len(names){return "",errors.New("invalid PostgreSQL selection")}
            p.Database=names[i]
            if err=json.NewEncoder(selection).Encode(i);err!=nil{return "",err}
            select{
            case line=<-result:
            case <-ctx.Done():_ = cmd.Process.Kill();return "",ctx.Err()
            case <-time.After(timeout):_ = cmd.Process.Kill();return "",errors.New("database selection timed out")
            }
        }
        fallback:=implicitPostgres&&p.IsPostgreSQL()&&line=="ready postgres"
        if line!="ready"&&!fallback{_ = cmd.Process.Kill();return "",parseStartupFailure(line,ProfileTarget(p),pending)}
        current,err:=r.Store.Get(p.ID);if err!=nil{return "",err}
        if p.IsPostgreSQL(){
            if !current.IsPostgreSQL()||current.AccountID!=p.AccountID{return "",errors.New("PostgreSQL device changed")}
            current.Database=p.Database
            if fallback{
                current.Database="postgres"
                path,err=r.Find(ctx,current);if err!=nil{return "",err};if path==""{return "",errors.New("PostgreSQL fallback connection unavailable")}
            }
        }
        if p.IsMySQL(){current.Database=p.Database}
        *profile=current
        return path,nil
    case <-ctx.Done():_ = cmd.Process.Kill();return "",ctx.Err()
    case <-time.After(timeout):_ = cmd.Process.Kill();return "",errors.New("database approval timed out")
    }
}
func(r Runtime)saveAuthenticatedProfile(start Startup,selected janus.Profile)(janus.Profile,error){
    if start.Pending{return r.Store.RegisterDatabase(selected,start.Account)}
    if selected.DeviceRecord()!=start.Profile.DeviceRecord(){
        if _,err:=r.Store.SaveDatabaseTransport(start.Profile,start.Account,selected.DatabaseTLS,selected.DatabaseTLSPin);err!=nil{return selected,err}
    }else if current,err:=r.Store.Get(selected.ID);err!=nil||current!=selected.DeviceRecord(){return selected,errors.New("database changed during authentication")}
    // The store contains only the device. The owner retains its actual database.
    return selected,nil
}
func(r Runtime)RunOwner(ctx context.Context,start Startup)error{
    switch start.Input{
    case credentialinput.GUI,credentialinput.TTY,credentialinput.Unavailable:ctx=credentialinput.WithMode(ctx,start.Input)
    default:return errors.New("invalid database credential input mode")
    }
    p:=start.Profile
    if start.SelectDatabase&&(!p.IsPostgreSQL()||start.Pending||start.Enroll||!start.ImplicitPostgres){return errors.New("invalid PostgreSQL discovery")}
    if !p.IsNetworkDatabase()||store.Validate(p)!=nil||filepath.Dir(start.Socket)!=r.directory(p)||!strings.HasSuffix(start.Socket,".sock"){return errors.New("invalid database startup")}
    if start.Account.Provider!=p.Type||start.Account.ID!=p.AccountID||start.Account.Host!=p.Host||start.Account.Port!=p.Port||start.Account.User!=p.User{return errors.New("database account binding mismatch")}
    if !start.Enroll{account,err:=r.Store.Account(start.Account.ID);if err!=nil||account!=start.Account{return errors.New("database account changed")}}
    initial:=p.Database
    if p.IsMySQL(){p=p.DeviceRecord()}
    var saved janus.Profile
    if p.IsPostgreSQL(){saved.Database=p.Database}
    if !start.Pending{current,err:=r.Store.Get(p.ID);if err!=nil||current!=p.DeviceRecord(){return errors.New("database target changed")};saved=p}
    if start.Pending&&p.DatabaseTLSPin!=""{return errors.New("new device cannot supply a saved certificate")}
    if start.UpgradeTLS{
        if start.Pending||p.DatabaseTLS!="disabled"{return errors.New("invalid transport upgrade")}
        p.DatabaseTLS="auto"
    }
    target:=ProfileTarget(p)
    if err:=ValidateTarget(target);err!=nil{return err}
    var approved trustDecision
    var approvedFingerprint string
    prompt:=func(ctx context.Context,t Target,fingerprint string)trustDecision{
        if approved!=""&&approvedFingerprint==fingerprint{return approved}
        approved=confirmTransport(ctx,start.Account,t,fingerprint,saved);approvedFingerprint=fingerprint
        return approved
    }
    var db *sql.DB
    var selected janus.Profile
    var secret []byte
    var err error
    if start.Enroll{
        err=Enroll(ctx,start.Account,r.Namespace,saved,func(candidate []byte)error{
            var loginErr error
            db,selected,loginErr=r.openStartup(ctx,&start,p,candidate,prompt)
            return loginErr
        },target.ApprovalMode())
        if err!=nil&&db!=nil{db.Close()}
    }else{
        secret,err=DatabasePassword(ctx,start.Account,r.Namespace,false,saved,target.ApprovalMode());if err!=nil{return err}
        db,selected,err=r.openStartup(ctx,&start,p,secret,prompt)
    }
    if err==nil&&start.SelectDatabase{
        selected,err=r.saveAuthenticatedProfile(start,selected)
        if err==nil{
            start.Profile=selected
            db,selected,err=r.chooseBeforeServing(ctx,selected,db,secret,os.Stdin,os.Stdout,prompt)
        }
        if err!=nil&&db!=nil{db.Close()}
    }
    fallback:=!start.SelectDatabase&&selected.Database!=p.Database
    p=selected
    for i:=range secret{secret[i]=0};if err!=nil{return err}
    if db==nil{
        // An already connected postgres owner was found after the role database failed.
        _,err=fmt.Fprintln(os.Stdout,"ready postgres");return err
    }
    defer db.Close()
    if p.IsMySQL()&&start.Pending&&initial!=""{
        // Validate the requested database before registering, then discard the
        // physical connection. The reusable owner never has a default schema.
        conn,err:=db.Conn(ctx);if err!=nil{return connectionError(target,err)}
        err=useMySQL(ctx,conn,initial);conn.Close();if err!=nil{return err}
    }
    if start.Input==credentialinput.TTY{
        if _,err=syscall.Setsid();err!=nil{return errors.New("cannot detach authenticated database owner")}
    }
    p,err=r.saveAuthenticatedProfile(start,p);if err!=nil{return err}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:start.Socket,Net:"unix"});if err!=nil{return err};defer listener.Close();defer os.Remove(start.Socket)
    if err:=os.Chmod(start.Socket,0600);err!=nil{return err}
    currentAccount,err:=r.Store.Account(start.Account.ID);if err!=nil{return err};expected:=start.Account;expected.Name=currentAccount.Name;if currentAccount!=expected{return errors.New("account changed during authentication")};start.Account=currentAccount
    sessions:=NewDeviceSessions(db,p)
    sessions.authorize=func()error{account,err:=r.Store.Account(start.Account.ID);if err!=nil||account!=start.Account{return errors.New("database account authorization was revoked")};return nil}
    sessions.admit=func()error{current,err:=r.Store.Get(p.ID);if err!=nil||Binding(current)!=Binding(p.DeviceRecord()){return errors.New("database target changed or was removed")};return nil}
    ready:="ready";if fallback{ready="ready postgres"}
    if _,err:=fmt.Fprintln(os.Stdout,ready);err!=nil{return err}
    // Detach readiness output; the long-lived owner never prints query data.
    os.Stdout.Close()
    owner,cancel:=context.WithCancel(ctx);defer cancel()
    go func(){ticker:=time.NewTicker(time.Second);defer ticker.Stop();idle:=time.Now();for{select{case <-owner.Done():return;case <-ticker.C:account,err:=r.Store.Account(start.Account.ID);if err!=nil||account!=start.Account{cancel();return};if sessions.admit()!=nil{sessions.Disconnect()};if len(sessions.List())>0{idle=time.Now()}else if !sessions.Accepting()||time.Since(idle)>15*time.Minute{cancel();return}}}}()
    return Serve(owner,listener,sessions)
}
