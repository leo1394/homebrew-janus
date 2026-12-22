package sessionserve

import (
    "bufio"
    "context"
    "crypto/rand"
    "database/sql"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "strconv"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type scope struct{Schema string `json:"schema,omitempty"`;Access string `json:"access,omitempty"`;Operations []string `json:"operations"`;Database string `json:"database,omitempty"`;ReadAccess string `json:"readAccess,omitempty"`}
type leaseRequest struct{Resource string `json:"resourceID"`;Scope scope `json:"scope"`;Task string `json:"taskDescription"`}
type execution struct{Session string `json:"sessionID"`;Operation string `json:"operation"`;SQL string `json:"sql"`;Args []any `json:"args"`;Table string `json:"table"`;MaxRows int `json:"maxRows"`;Timeout int `json:"timeoutMs"`}
type backend interface{Execute(context.Context,execution)(database.ReadResult,error);Close()}
type backendFactory func(context.Context,store.Account,janus.Profile,string,leaseRequest,time.Duration)(backend,error)
type sqlBackend struct{db *sql.DB;conn *sql.Conn;schema string}
func(b *sqlBackend)Execute(ctx context.Context,e execution)(database.ReadResult,error){if e.Operation=="sql.alter"{return database.AlterSQL(ctx,b.conn,b.schema,e.SQL,e.Args)};if e.Operation=="sql.insert"||e.Operation=="sql.update"||e.Operation=="sql.delete"{return database.WriteSQL(ctx,b.conn,b.schema,e.Operation,e.SQL,e.Args)};return database.ReadSQL(ctx,b.conn,b.schema,e.Operation,e.Table,e.SQL,e.Args,e.MaxRows)}
func(b *sqlBackend)Close(){b.conn.Close();b.db.Close()}
func productionBackend(s store.Store)backendFactory{return func(ctx context.Context,a store.Account,p janus.Profile,namespace string,r leaseRequest,idle time.Duration)(backend,error){
    schema:=r.Scope.Database
    if p.IsPostgreSQL(){
        if r.Scope.Access!="read"||r.Scope.Database!=p.Database||!database.PostgresReadSchema(r.Scope.Schema){return nil,errors.New("scope_denied")}
        schema=r.Scope.Schema
    }
    connected,err:=openConnectedBackend(ctx,s,p,schema);if err!=nil{return nil,err}
    if !writeScope(r.Scope){return connected,nil}
    target:=database.ProfileTarget(p);target.Database=r.Scope.Database
    secret,err:=database.DatabasePassword(ctx,a,namespace,false,p,target.ApprovalMode(),r.Scope.Database,"",strconv.Itoa(int(idle/time.Minute)),"write");if err!=nil{connected.Close();return nil,errors.New("approval_denied")}
    db,err:=database.Open(ctx,target,secret);for i:=range secret{secret[i]=0};if err!=nil{connected.Close();return nil,errors.New("database_connection_failed")}
    conn,err:=db.Conn(ctx);if err!=nil{db.Close();connected.Close();return nil,errors.New("database_connection_failed")}
    connected.writer=&sqlBackend{db:db,conn:conn,schema:r.Scope.Database}
    if !connected.Live(ctx){connected.Close();return nil,errors.New("mysql_connection_required")};return connected,nil
}}
func validName(v string)bool{if len(v)==0||len(v)>64{return false};for i,c:=range []byte(v){if !(c>='a'&&c<='z'||c>='A'&&c<='Z'||c=='_'||i>0&&c>='0'&&c<='9'){return false}};return true}
func writeScope(s scope)bool{return s.Access=="write"}
func normalizeLease(r *leaseRequest)bool{
    if r.Scope.Database!=""&&!validName(r.Scope.Database)||len(r.Task)>512||len(r.Scope.Operations)>6{return false}
    if r.Scope.Access!=""&&r.Scope.Access!="read"&&r.Scope.Access!="write"||r.Scope.ReadAccess!=""&&r.Scope.ReadAccess!="all-accessible-databases"{return false}
    for _,c:=range r.Task{if c<32||c==127{return false}}
    write:=r.Scope.Access=="write";seen:=map[string]bool{}
    for _,op:=range r.Scope.Operations{if seen[op]{return false};seen[op]=true;switch op{case "sql.query","sql.inspect":case "sql.insert","sql.update","sql.delete","sql.alter":write=true;default:return false}}
    if write{if r.Scope.Access=="read"||!validName(r.Scope.Database){return false};r.Scope.Access="write";r.Scope.Operations=[]string{"sql.query","sql.inspect","sql.insert","sql.update","sql.delete","sql.alter"}}else{r.Scope.Access="read";r.Scope.Operations=[]string{"sql.query","sql.inspect"}}
    r.Scope.ReadAccess="all-accessible-databases";return true
}
func normalizeDatabaseLease(p janus.Profile,r *leaseRequest)bool{
    if p.IsMySQL(){return r.Scope.Schema==""&&normalizeLease(r)}
    if !p.IsPostgreSQL()||r.Scope.Database!=""&&r.Scope.Database!=p.Database||r.Scope.ReadAccess!=""&&r.Scope.ReadAccess!="current-database"{return false}
    if r.Scope.Schema==""{r.Scope.Schema="public"}
    r.Scope.Database="";r.Scope.ReadAccess=""
    if !database.PostgresReadSchema(r.Scope.Schema)||!normalizeLease(r)||writeScope(r.Scope){return false}
    r.Scope.Database=p.Database;r.Scope.ReadAccess="current-database";return true
}
func safeError(err error)string{
    switch err.Error(){case "postgresql_connection_required","postgresql_owner_upgrade_required","mysql_connection_required","mysql_owner_upgrade_required", "ddl_outcome_unknown_do_not_retry", "write_failed_not_retried","write_outcome_unknown_do_not_retry","transactional_table_required", "approval_denied","database_connection_failed","readonly_account_required","sql_not_supported","invalid_parameters","unsupported_operation","readonly_transaction_unavailable","base_table_required","sql_failed_not_retried","result_limit_exceeded","result_decode_failed","query_interrupted_partial_results_discarded","transaction_cleanup_failed":return err.Error()}
    if errors.Is(err,context.DeadlineExceeded){return "operation_timeout"};if errors.Is(err,context.Canceled){return "authorization_ended"};return "operation_failed"
}
type completion struct{request envelope;value database.ReadResult;err error}
func serveMySQL(parent context.Context,s store.Store,namespace string,input io.Reader,output io.Writer,idle time.Duration,factory backendFactory)error{
    return serveDatabase("mysql",parent,s,namespace,input,output,idle,factory)
}
func serveDatabase(provider string,parent context.Context,s store.Store,namespace string,input io.Reader,output io.Writer,idle time.Duration,factory backendFactory)error{
    ctx,cancel:=context.WithCancel(parent);defer cancel()
    lines:=make(chan []byte,1);readErrors:=make(chan error,1)
    go func(){scan:=bufio.NewScanner(input);scan.Buffer(make([]byte,4096),65536);defer close(lines);for scan.Scan(){line:=append([]byte(nil),scan.Bytes()...);select{case lines<-line:case <-ctx.Done():return}};if scan.Err()!=nil{readErrors<-errors.New("invalid_request")};cancel()}()
    var b backend;var workers sync.WaitGroup;defer func(){cancel();workers.Wait();if b!=nil{b.Close()}}()
    var listener *net.UnixListener;var socket string
    defer func(){if listener!=nil{listener.Close();os.Remove(socket)}}()
    var p janus.Profile;var account store.Account;var requested leaseRequest;var id string
    var mu sync.Mutex;last:=time.Now()
    fresh:=func()bool{current,err:=s.Get(p.ID);if err!=nil||current!=p.DeviceRecord(){return false};a,err:=s.Account(account.ID);return err==nil&&a==account}
    emit:=func(q envelope,r any)error{return json.NewEncoder(output).Encode(map[string]any{"version":1,"requestID":q.ID,"response":r})}
    results:=make(chan completion,1);busy:=false
    ticker:=time.NewTicker(time.Second);defer ticker.Stop()
    for{select{
    case <-ctx.Done():select{case err:=<-readErrors:return err;default:return nil}
    case <-ticker.C:
        if b!=nil{mu.Lock();expired:=time.Since(last)>idle;mu.Unlock();if expired||!fresh(){return nil};if live,ok:=b.(interface{Live(context.Context)bool});ok&&!live.Live(ctx){return nil}}
    case done:=<-results:
        busy=false
        if !fresh()||ctx.Err()!=nil{return nil}
        if done.err!=nil{if err:=emit(done.request,map[string]any{"error":safeError(done.err)});err!=nil{return err}}else{mu.Lock();last=time.Now();mu.Unlock();if err:=emit(done.request,map[string]any{"result":done.value});err!=nil{return err}}
    case line,ok:=<-lines:
        if !ok{return nil};var q envelope
        if decode(line,&q)!=nil||q.Version!=1||q.ID==""||len(q.ID)>128{return errors.New("invalid_request")}
        response:=map[string]any{"error":"unsupported_operation"}
        switch q.Method{
        case "session.request":
            if b!=nil{response["error"]="session_already_active";break}
            var r leaseRequest;if decode(q.Parameters,&r)!=nil{response["error"]="invalid_scope";break}
            var err error;p,err=s.Get(databaseResourceID(r.Resource));if err!=nil||!p.IsNetworkDatabase()||p.Type!=provider{response["error"]="resource_unavailable";break}
            if p.IsPostgreSQL(){
                p.Database=r.Scope.Database
                if p.Database==""{
                    names,err:=(database.Runtime{Store:s}).ActivePostgres(ctx,p)
                    if err!=nil||len(names)==0{response["error"]="postgresql_connection_required";break}
                    if len(names)>1{response["error"]="invalid_scope";response["next"]="Select one connected database in scope.database.";break}
                    p.Database=names[0]
                }
                if store.Validate(p)!=nil{response["error"]="invalid_scope";break}
            }
            if !normalizeDatabaseLease(p,&r){response["error"]="invalid_scope";break}
            account,err=s.Account(p.AccountID);if err!=nil||account.Provider!=provider||account.Host!=p.Host||account.User!=p.User||account.Port!=p.Port{response["error"]="resource_unavailable";break}
            b,err=factory(ctx,account,p,namespace,r,idle);if err!=nil{code:=safeError(err);response["error"]=code;if code==provider+"_connection_required"{response["next"]="Connect this saved device first: janus connect "+p.ID}else if code==provider+"_owner_upgrade_required"{response["next"]="This connected owner does not support read reuse. With the matching CLI, run janus disconnect "+p.ID+", then janus connect "+p.ID+". Existing interactive sessions are preserved by disconnect."};break};if !fresh(){return nil};requested=r
            if _,remote:=b.(*restrictedReader);remote{requested.Scope.ReadAccess="current-database"}
            token:=make([]byte,16);if _,err=rand.Read(token);err!=nil{return errors.New("session_unavailable")};id=hex.EncodeToString(token)
            dir:=filepath.Join(s.Root,provider);if store.SecureDir(dir)!=nil{return errors.New("session_unavailable")};socket=filepath.Join(dir,id[:16]+".sock")
            listener,err=net.ListenUnix("unix",&net.UnixAddr{Name:socket,Net:"unix"});if err!=nil{return errors.New("session_unavailable")};if os.Chmod(socket,0600)!=nil{return errors.New("session_unavailable")}
            mu.Lock();last=time.Now();mu.Unlock()
            go func(){<-ctx.Done();listener.Close()}()
            go func(){for{conn,err:=listener.AcceptUnix();if err!=nil{return};func(){defer conn.Close();if !database.SameUser(conn){return};for n:=0;n<16;n++{conn.SetDeadline(time.Now().Add(2*time.Second));var r database.Request;if json.NewDecoder(io.LimitReader(conn,4096)).Decode(&r)!=nil{return};reply:=database.Response{ID:r.ID};mu.Lock();used:=last;mu.Unlock();revoke:=false
                switch r.Method{case "list":reply.Sessions=[]database.SessionInfo{};if ctx.Err()==nil{reply.Sessions=append(reply.Sessions,database.SessionInfo{ID:id,DeviceID:p.ID,AccountID:account.ID,Provider:provider,Database:requested.Scope.Database,State:"active",LastUsed:used})};case "close","revoke":if r.SessionID!=id{reply.Error="unknown SQL authorization"}else{revoke=true};default:reply.Error="unsupported authorization control operation"}
                _ = json.NewEncoder(conn).Encode(reply);if revoke{cancel();return}}
            }()}}()
            response=map[string]any{"sessionID":id,"state":"active","adapter":provider,"scope":requested.Scope}
        case "session.list":
            var params struct{};if decode(q.Parameters,&params)!=nil{break};rows:=[]any{};if b!=nil{rows=append(rows,map[string]any{"sessionID":id,"state":"active","resourceID":p.ID,"adapter":provider,"scope":requested.Scope,"inFlight":busy})};response=map[string]any{"sessions":rows}
        case "session.revoke":
            var r struct{Session string `json:"sessionID"`};if decode(q.Parameters,&r)!=nil||b==nil||r.Session!=id{response["error"]="unknown_session";break};if err:=emit(q,map[string]any{"revoked":true});err!=nil{return err};return nil
        case "session.execute":
            var e execution;if decode(q.Parameters,&e)!=nil{response["error"]="invalid_parameters";break}
            if b==nil||e.Session!=id{response["error"]="unknown_session";break};mu.Lock();expired:=time.Since(last)>idle;mu.Unlock();if expired||!fresh(){return nil};if busy{response["error"]="session_busy";break}
            permitted:=false;for _,op:=range requested.Scope.Operations{if op==e.Operation{permitted=true}};if !permitted{response["error"]="scope_denied";break}
            if e.MaxRows==0{e.MaxRows=1000};if e.Timeout==0{e.Timeout=10000}
            if e.MaxRows<1||e.MaxRows>1000||e.Timeout<1||e.Timeout>60000||e.Operation=="sql.query"&&e.Table!=""||e.Operation=="sql.inspect"&&(e.SQL!=""||len(e.Args)!=0){response["error"]="invalid_parameters";break}
            if e.Operation=="sql.query"{var err error;if p.IsPostgreSQL(){err=database.ValidatePostgresRead(requested.Scope.Schema,e.SQL,e.Args)}else{_,err=database.ValidateReadQuery(e.SQL,e.Args)};if err!=nil{response["error"]=safeError(err);break}}
            if e.Operation!="sql.query"&&e.Operation!="sql.inspect"{if e.Table!=""{response["error"]="invalid_parameters";break};var err error;if e.Operation=="sql.alter"{_,err=database.ValidateAlterQuery(e.SQL,e.Args)}else{_,err=database.ValidateWriteQuery(e.Operation,e.SQL,e.Args)};if err!=nil{response["error"]=safeError(err);break}}
            busy=true;workers.Add(1)
            go func(q envelope,e execution){defer workers.Done();operation,stop:=context.WithTimeout(ctx,time.Duration(e.Timeout)*time.Millisecond);defer stop();value,err:=b.Execute(operation,e);if operation.Err()!=nil&&(e.Operation=="sql.query"||e.Operation=="sql.inspect"){err=operation.Err()};results<-completion{q,value,err}}(q,e)
            continue
        }
        if ctx.Err()!=nil{return nil};if err:=emit(q,response);err!=nil{return err}
    }}
}
