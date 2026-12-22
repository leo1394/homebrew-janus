package sessionserve

import (
    "context"
    "errors"
    "io"
    "net"
    "strconv"
    "strings"
    "time"

    approval "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type restrictedReader struct{ backend }

func(b *restrictedReader)Execute(ctx context.Context,e execution)(database.ReadResult,error){
    if e.Operation=="sql.query"{
        table,err:=database.ValidateReadQuery(e.SQL,e.Args)
        if err!=nil||strings.Contains(table,"."){return database.ReadResult{},errors.New("sql_not_supported")}
    }else if e.Operation!="sql.inspect"{return database.ReadResult{},errors.New("unsupported_operation")}
    return b.backend.Execute(ctx,e)
}

// ServeRemote is used only by the isolated service. Never reuse an existing
// interactive connection, a local password prompt or an agent-owned registry.
func ServeRemote(parent context.Context,s store.Store,stream io.ReadWriteCloser,g approval.Authorizer,expected janus.Profile,host,actor,revision string,secret func()([]byte,error))error{
    return serveApproved(parent,s,stream,g,expected,host,actor,revision,func(link context.Context,p janus.Profile)(backend,error){
        password,err:=secret()
        defer clear(password)
        if err!=nil||len(password)==0{return nil,errors.New("database_connection_failed")}
        db,err:=database.Open(link,database.ProfileTarget(p),password)
        if err!=nil{return nil,errors.New("database_connection_failed")}
        conn,err:=db.Conn(link)
        if err!=nil{db.Close();return nil,errors.New("database_connection_failed")}
        return &sqlBackend{db:db,conn:conn,schema:p.Database},nil
    })
}

func serveApproved(parent context.Context,s store.Store,stream io.ReadWriteCloser,g approval.Authorizer,expected janus.Profile,host,actor,revision string,open func(context.Context,janus.Profile)(backend,error))error{
    ctx,cancel:=context.WithCancel(parent)
    defer cancel()
    defer stream.Close()
    context.AfterFunc(ctx,func(){stream.Close()})
    factory:=func(link context.Context,a store.Account,p janus.Profile,_ string,r leaseRequest,_ time.Duration)(backend,error){
        if p!=expected.DeviceRecord()||p.DatabaseTLS!=""||!validName(expected.Database)||r.Scope.Database!=expected.Database||r.Scope.Access!="read"{
            return nil,errors.New("approval_denied")
        }
        p.Database=expected.Database
        t:=approval.Target{Host:host,Actor:actor,Device:p.ID,Address:p.User+"@"+net.JoinHostPort(p.Host,strconv.Itoa(p.Port)),Database:p.Database,Revision:revision}
        lease,end:=context.WithCancel(link)
        if err:=g.Wait(lease,cancel,t);err!=nil{end();return nil,err}
        if link.Err()!=nil{end();return nil,errors.New("approval_denied")}
        b,err:=open(lease,p)
        if err!=nil{end();return nil,err}
        context.AfterFunc(link,end)
        return &restrictedReader{b},nil
    }
    return serveDatabase("mysql",ctx,s,"",stream,stream,15*time.Minute,factory)
}
