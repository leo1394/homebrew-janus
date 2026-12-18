package database

import (
    "context"
    "crypto/rand"
    "crypto/tls"
    "database/sql"
    "encoding/hex"
    "errors"
    "fmt"
    "strings"
    "sync"
    "time"

    mysql "github.com/go-sql-driver/mysql"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type SessionInfo struct {
    ID string `json:"id"`
    DeviceID string `json:"deviceId,omitempty"`
    AccountID string `json:"accountId,omitempty"`
    Provider string `json:"provider,omitempty"`
    Database string `json:"database,omitempty"`
    State string `json:"state"`
    LastUsed time.Time `json:"lastUsed"`
}

type sqlSession struct {
    mu sync.Mutex
    info SessionInfo
    conn *sql.Conn
    cancel context.CancelFunc
    readOnly bool
    closed bool
}

type Sessions struct {
    mu sync.Mutex
    db *sql.DB
    profile janus.Profile
    binding string
    deviceID string
    accepting bool
    authorize func()error
    admit func()error
    sessions map[string]*sqlSession
}

func NewDeviceSessions(db *sql.DB,p janus.Profile)*Sessions{
    if p.IsMySQL(){p=p.DeviceRecord()}
    s:=NewSessions(db,p.ID);s.binding=Binding(p);s.profile=p;return s
}
func NewSessions(db *sql.DB,deviceID string)*Sessions{return &Sessions{db:db,deviceID:deviceID,accepting:true,sessions:map[string]*sqlSession{}}}
func(s *Sessions)Open(ctx context.Context)(SessionInfo,error){return s.open(ctx,false,"")}
func(s *Sessions)OpenRead(ctx context.Context)(SessionInfo,error){return s.open(ctx,true,"")}
func useMySQL(ctx context.Context,conn *sql.Conn,name string)error{
    if name==""||len(name)>64||strings.IndexFunc(name,func(r rune)bool{return r<32||r==127})>=0{return connectionFailure("invalid MySQL database name")}
    query:="USE `"+strings.ReplaceAll(name,"`","``")+"`"
    if _,err:=conn.ExecContext(ctx,query);err!=nil{return connectionError(Target{Provider:"mysql"},err)}
    return nil
}

func(s *Sessions)open(ctx context.Context,readOnly bool,initial string)(SessionInfo,error){
    if initial!=""&&(!s.profile.IsMySQL()||readOnly){return SessionInfo{},errors.New("invalid database selection")}
    if s.authorize!=nil{if err:=s.authorize();err!=nil{return SessionInfo{},err}}
    if s.admit!=nil{if err:=s.admit();err!=nil{return SessionInfo{},err}}
    s.mu.Lock();defer s.mu.Unlock()
    if !s.accepting{return SessionInfo{},errors.New("database is disconnected; new sessions are disabled")}
    if len(s.sessions)>=8{return SessionInfo{},errors.New("database session limit reached")}
    conn,err:=s.db.Conn(ctx);if err!=nil{
        // A reused owner opens fresh physical connections. Stop admitting new
        // sessions if TLS changes and let the next interactive connect recheck.
        var verification *tls.CertificateVerificationError
        if errors.As(err,&verification)||errors.Is(err,mysql.ErrNoTLS)||errors.Is(err,pgNoTLS){
            s.accepting=false
            return SessionInfo{},errors.New("Database TLS verification failed while opening a new session. Reconnect to check the server certificate and TLS settings.")
        }
        return SessionInfo{},errors.New("cannot open database session")
    }
    if initial!=""{
        if err:=useMySQL(ctx,conn,initial);err!=nil{conn.Close();return SessionInfo{},err}
    }
    var id [16]byte;if _,err:=rand.Read(id[:]);err!=nil{conn.Close();return SessionInfo{},err}
    info:=SessionInfo{ID:hex.EncodeToString(id[:]),DeviceID:s.deviceID,State:"active",LastUsed:time.Now()}
    if s.profile.IsNetworkDatabase(){info.Provider=s.profile.Type;info.AccountID=s.profile.AccountID;info.Database=initial}
    if s.profile.IsPostgreSQL(){info.Database=s.profile.Database}
    s.sessions[info.ID]=&sqlSession{info:info,conn:conn,readOnly:readOnly}
    return info,nil
}
func(s *Sessions)Disconnect(){s.mu.Lock();s.accepting=false;var ids []string;for id,v:=range s.sessions{if v.readOnly{ids=append(ids,id)}};s.mu.Unlock();for _,id:=range ids{_ = s.Close(id)}}
func(s *Sessions)Accepting()bool{s.mu.Lock();defer s.mu.Unlock();return s.accepting}
func(s *Sessions)List()[]SessionInfo{
    s.mu.Lock();rows:=make([]*sqlSession,0,len(s.sessions));for _,v:=range s.sessions{rows=append(rows,v)};s.mu.Unlock()
    out:=make([]SessionInfo,0,len(rows));for _,v:=range rows{v.mu.Lock();out=append(out,v.info);v.mu.Unlock()};return out
}
func(s *Sessions)Close(id string)error{
    s.mu.Lock();v:=s.sessions[id];s.mu.Unlock();if v==nil{return errors.New("unknown database session")}
    v.mu.Lock();if v.closed{v.mu.Unlock();return nil};v.closed=true;v.info.State="closed";if v.cancel!=nil{v.cancel()};v.mu.Unlock()
    // Conn.Close waits for an admitted operation; cancellation runs first.
    err:=v.conn.Close()
    s.mu.Lock();delete(s.sessions,id);s.mu.Unlock()
    if err!=nil{return errors.New("database session cleanup failed")};return nil
}
func(s *Sessions)Shutdown(){s.Disconnect();for _,v:=range s.List(){_ = s.Close(v.ID)};s.db.Close()}
func(s *Sessions)Expire(before time.Time){for _,v:=range s.List(){if v.LastUsed.Before(before){_ = s.Close(v.ID)}}}

type Result struct {
    Command string `json:"command,omitempty"`
    Truncated bool `json:"truncated,omitempty"`
    Columns []string `json:"columns"`
    Rows [][]*string `json:"rows"`
}

// Query never retries. A transport failure may follow a committed server write;
// callers must not silently replay the SQL. Multi-statements are driver-disabled.
func(s *Sessions)Query(ctx context.Context,id,statement string)(Result,error){
    if s.authorize!=nil{if err:=s.authorize();err!=nil{return Result{},err}}
    if len(statement)==0||len(statement)>256<<10{return Result{},errors.New("SQL statement is empty or too large")}
    s.mu.Lock();v:=s.sessions[id];s.mu.Unlock();if v==nil{return Result{},errors.New("unknown database session")}
    v.mu.Lock()
    if v.readOnly{v.mu.Unlock();return Result{},errors.New("read_only_session")}
    if v.closed||v.cancel!=nil{v.mu.Unlock();return Result{},errors.New("database session is closed or busy")}
    request,cancel:=context.WithTimeout(ctx,60*time.Second);v.cancel=cancel;v.mu.Unlock()
    defer func(){cancel();v.mu.Lock();v.cancel=nil;v.info.LastUsed=time.Now();v.mu.Unlock()}()
    if s.profile.IsPostgreSQL(){return postgresQuery(request,v.conn,statement)}
    rows,err:=v.conn.QueryContext(request,statement)
    if err!=nil{var serverError *mysql.MySQLError;if errors.As(err,&serverError){return Result{},fmt.Errorf("MySQL error %d; statement was not retried",serverError.Number)};_ = s.Close(id);return Result{},errors.New("SQL failed or connection interrupted; execution outcome may be unknown; statement was not retried")}
    defer rows.Close()
    columns,err:=rows.Columns();if err!=nil{return Result{},errors.New("cannot read query columns")}
    if len(columns)>1024{return Result{},errors.New("query has too many columns")}
    result:=Result{Columns:columns,Rows:[][]*string{}};size:=0
    for rows.Next(){
        if len(result.Rows)>=1000{return Result{},errors.New("query result exceeds 1000 rows; add a LIMIT")}
        values:=make([]sql.NullString,len(columns));dest:=make([]any,len(columns));for i:=range values{dest[i]=&values[i]}
        if err:=rows.Scan(dest...);err!=nil{return Result{},errors.New("cannot decode query result")}
        row:=make([]*string,len(columns));for i,value:=range values{if value.Valid{value:=value.String;size+=len(value);row[i]=&value}}
        if size>1<<20{return Result{},errors.New("query result exceeds 1 MiB")};result.Rows=append(result.Rows,row)
    }
    if err:=rows.Err();err!=nil{rows.Close();_ = s.Close(id);return Result{},errors.New("query interrupted; partial results discarded; statement was not retried")}
    if s.profile.IsMySQL()&&isUseStatement(statement){
        // Ask the same physical connection for the effective database, including
        // quoted identifiers and server case normalization. Never replay USE.
        var name sql.NullString
        if err:=v.conn.QueryRowContext(request,"SELECT DATABASE()").Scan(&name);err!=nil{name=sql.NullString{}}
        v.mu.Lock();v.info.Database=name.String;v.mu.Unlock()
    }
    return result,nil
}

func isUseStatement(statement string)bool{
    q:=strings.TrimSpace(statement)
    for len(q)>0{
        var rest string
        var ok bool
        switch{
        case strings.HasPrefix(q,"/*!"):return true // executable comment may select a database
        case strings.HasPrefix(q,"/*"):_,rest,ok=strings.Cut(q[2:],"*/")
        case q[0]=='#'||(strings.HasPrefix(q,"--")&&len(q)>2&&q[2]<=' '):_,rest,ok=strings.Cut(q,"\n")
        default:return len(q)>3&&strings.EqualFold(q[:3],"use")&&strings.ContainsRune(" \t\r\n\x60/",rune(q[3]))
        }
        if !ok{return false}
        q=strings.TrimSpace(rest)
    }
    return false
}

// Read sessions inherit only the connected owner's read capability, never its
// unrestricted interactive SQL method. Disconnect fences these sessions.
func(s *Sessions)CheckRead(id string,touch bool)error{
    if !s.Accepting(){if s.profile.IsPostgreSQL(){return errors.New("postgresql_connection_required")};return errors.New("mysql_connection_required")}
    if s.authorize!=nil{if err:=s.authorize();err!=nil{return errors.New("authorization_ended")}}
    if s.admit!=nil{if err:=s.admit();err!=nil{return errors.New("authorization_ended")}}
    s.mu.Lock();v:=s.sessions[id];s.mu.Unlock();if v==nil{return errors.New("authorization_ended")}
    v.mu.Lock();defer v.mu.Unlock();if v.closed||!v.readOnly{return errors.New("authorization_ended")};if touch{v.info.LastUsed=time.Now()};return nil
}
func(s *Sessions)Read(ctx context.Context,id,database,operation,table,statement string,args []any,maxRows,timeout int,schemas ...string)(ReadResult,error){
    if err:=s.CheckRead(id,false);err!=nil{return ReadResult{},err}
    if operation!="sql.query"&&operation!="sql.inspect"||timeout<1||timeout>60000{return ReadResult{},errors.New("invalid_parameters")}
    s.mu.Lock();v:=s.sessions[id];s.mu.Unlock();if v==nil{return ReadResult{},errors.New("authorization_ended")}
    v.mu.Lock();if v.closed||v.cancel!=nil{v.mu.Unlock();return ReadResult{},errors.New("authorization_ended")}
    request,cancel:=context.WithTimeout(ctx,time.Duration(timeout)*time.Millisecond);v.cancel=cancel;v.mu.Unlock()
    var result ReadResult;var err error
    if s.profile.IsPostgreSQL(){
        if database!=s.profile.Database||len(schemas)!=1{err=errors.New("invalid_parameters")}else{result,err=readPostgres(request,v.conn,schemas[0],operation,table,statement,args,maxRows)}
    }else{result,err=ReadSQL(request,v.conn,database,operation,table,statement,args,maxRows)}
    cancel();v.mu.Lock();v.cancel=nil;if err==nil{v.info.LastUsed=time.Now()};v.mu.Unlock()
    if err==nil{err=s.CheckRead(id,false)};if err!=nil{return ReadResult{},err};return result,nil
}
