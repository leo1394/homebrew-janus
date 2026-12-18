package database

import (
    "bufio"
    "bytes"
    "io"
    "context"
    "encoding/json"
    "errors"
    "net"
    "os"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
)

type Request struct {
    ID string `json:"id"`
    Method string `json:"method"`
    SessionID string `json:"sessionId,omitempty"`
    SQL string `json:"sql,omitempty"`
    Database string `json:"database,omitempty"`
    Schema string `json:"schema,omitempty"`
    Table string `json:"table,omitempty"`
    Operation string `json:"operation,omitempty"`
    Args []any `json:"args,omitempty"`
    MaxRows int `json:"maxRows,omitempty"`
    Timeout int `json:"timeoutMs,omitempty"`
}
type Response struct {
    ID string `json:"id"`
    DeviceID string `json:"deviceId"`
    Binding string `json:"binding,omitempty"`
    Error string `json:"error,omitempty"`
    Session *SessionInfo `json:"session,omitempty"`
    Sessions []SessionInfo `json:"sessions,omitempty"`
    Result *Result `json:"result,omitempty"`
    Profile *deviceprofile.Section `json:"profile,omitempty"`
    Accepting bool `json:"accepting"`
    ReadAccessVersion int `json:"readAccessVersion,omitempty"`
    ReadResult *ReadResult `json:"readResult,omitempty"`
}

// Serve exposes the same-user owner interface. The read-open/read endpoints
// provide connected-session read access; they cannot use unrestricted query.
// Session identifiers alone never authorize execution on another connection.
func Serve(ctx context.Context,listener *net.UnixListener,sessions *Sessions)error{
    ctx,cancel:=context.WithCancel(ctx)
    var workers sync.WaitGroup
    stop:=make(chan struct{});defer close(stop)
    go func(){select{case <-ctx.Done():listener.Close();case <-stop:}}()
    ticker:=time.NewTicker(time.Minute);defer ticker.Stop()
    go func(){for{select{case <-ticker.C:sessions.Expire(time.Now().Add(-15*time.Minute));case <-stop:return}}}()
    defer func(){cancel();sessions.Shutdown();workers.Wait()}()
    for{
        conn,err:=listener.AcceptUnix();if err!=nil{if ctx.Err()!=nil{return nil};return err}
        if !sameUser(conn){conn.Close();continue}
        workers.Add(1);go func(){defer workers.Done();serveConnection(ctx,conn,sessions)}()
    }
}
func sameUser(conn *net.UnixConn)bool{
    raw,err:=conn.SyscallConn();if err!=nil{return false}
    var uid uint32;var peerErr error
    err=raw.Control(func(fd uintptr){uid,peerErr=socketPeerUID(int(fd))})
    return err==nil&&peerErr==nil&&uid==uint32(os.Getuid())
}
func serveConnection(ctx context.Context,conn *net.UnixConn,sessions *Sessions){
    defer conn.Close()
    ctx,cancel:=context.WithCancel(ctx);defer cancel()
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-ctx.Done():conn.Close();case <-done:}}()
    scopes:=map[string]string{}
    owned:=map[string]bool{};defer func(){for id:=range owned{_ = sessions.Close(id)}}()
    scanner:=bufio.NewScanner(conn);scanner.Buffer(make([]byte,4096),300<<10)
    lines:=make(chan []byte,1)
    go func(){defer close(lines);defer cancel();for{conn.SetReadDeadline(time.Now().Add(15*time.Minute));if !scanner.Scan(){return};line:=append([]byte(nil),scanner.Bytes()...);select{case lines<-line:case <-ctx.Done():return}}}()
    encoder:=json.NewEncoder(conn)
    for line:=range lines{
        var q Request
        decoder:=json.NewDecoder(bytes.NewReader(line));decoder.DisallowUnknownFields();decoder.UseNumber()
        if decoder.Decode(&q)!=nil||q.ID==""||len(q.ID)>128{return};var extra any;if decoder.Decode(&extra)!=io.EOF{return}
        reply:=Response{ID:q.ID,Accepting:sessions.Accepting(),DeviceID:sessions.deviceID,Binding:sessions.binding,ReadAccessVersion:1};var err error
        switch q.Method{
        case "status":
        case "open","open-mysql":
            if q.Method=="open-mysql"&&(!sessions.profile.IsMySQL()||q.Database==""){err=errors.New("invalid MySQL database selection");break}
            var info SessionInfo;info,err=sessions.open(ctx,false,q.Database);if err==nil{owned[info.ID]=true;reply.Session=&info}
        case "read-open":
            if sessions.profile.IsPostgreSQL()&&(q.Database!=sessions.profile.Database||!PostgresReadSchema(q.Schema)){err=errors.New("invalid_parameters");break}
            var info SessionInfo;info,err=sessions.OpenRead(ctx);if err==nil{owned[info.ID]=true;scopes[info.ID]=q.Schema;reply.Session=&info}
        case "read-status","read-touch":
            if !owned[q.SessionID]{err=errors.New("unknown_session");break};err=sessions.CheckRead(q.SessionID,q.Method=="read-touch")
        case "read":
            if !owned[q.SessionID]{err=errors.New("unknown_session");break}
            if sessions.profile.IsPostgreSQL()&&(scopes[q.SessionID]==""||scopes[q.SessionID]!=q.Schema){err=errors.New("scope_denied");break}
            var result ReadResult;result,err=sessions.Read(ctx,q.SessionID,q.Database,q.Operation,q.Table,q.SQL,q.Args,q.MaxRows,q.Timeout,q.Schema);if err==nil{reply.ReadResult=&result}
        case "can-switch":
            if !owned[q.SessionID]||!sessions.profile.IsPostgreSQL(){err=errors.New("unknown session");break}
            sessions.mu.Lock();v:=sessions.sessions[q.SessionID];sessions.mu.Unlock()
            if v==nil||v.readOnly||!postgresIdle(v.conn){err=errors.New("finish or roll back the current transaction before switching databases")}
        case "query":
            if !owned[q.SessionID]{err=errors.New("SQL session belongs to another connection");break}
            var result Result;result,err=sessions.Query(ctx,q.SessionID,q.SQL);if err==nil{reply.Result=&result}
        case "postgres-databases":
            section:=sessions.postgresCatalog(ctx);reply.Profile=&section
        case "profile":
            var section deviceprofile.Section
            if sessions.profile.IsPostgreSQL(){section,_=sessions.collectPostgresProfile(ctx,q.Database,q.Schema,q.Table)}else{section,_=sessions.CollectProfile(ctx,q.Database,q.Table)}
            reply.Profile=&section
        case "list":reply.Sessions=sessions.List()
        case "disconnect":sessions.Disconnect();reply.Accepting=false
        case "close","revoke":err=sessions.Close(q.SessionID);delete(owned,q.SessionID);delete(scopes,q.SessionID)
        default:err=errors.New("unsupported database operation")
        }
        if err!=nil{reply.Error=err.Error()}
        conn.SetWriteDeadline(time.Now().Add(15*time.Second))
        if encoder.Encode(reply)!=nil{return}
    }
}

// SameUser validates the kernel-reported peer identity for owner control sockets.
func SameUser(conn *net.UnixConn)bool{return sameUser(conn)}
