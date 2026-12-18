package database

import (
    "context"
    "database/sql"
    "errors"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func ProfileTarget(p janus.Profile)Target{
    return Target{Provider:p.Type,Host:p.Host,Port:p.Port,User:p.User,Database:p.Database,CAPEM:p.DatabaseCA,TLSMode:p.DatabaseTLS,TLSPin:p.DatabaseTLSPin}
}
func(t Target)ApprovalMode()string{
    if t.TLSPin!=""{return "pinned"}
    return t.TLSMode
}

type trustDecision string
const (
    trustOnce trustDecision="once"
    trustRemember trustDecision="remember"
)
type trustPrompt func(context.Context,Target,string)trustDecision

// Never reinterpret an explicitly selected database as a default.
func shouldTryPostgres(implicit bool,p janus.Profile,err error)bool{
    var failure *ConnectionError
    return implicit&&p.IsPostgreSQL()&&p.Database==p.User&&p.Database!="postgres"&&errors.As(err,&failure)&&failure.sqlState=="3D000"
}

// Verify the replacement against an active database when possible. Never
// grant a new transport exception while rotating a credential.
func VerifyCredential(ctx context.Context,p janus.Profile,password []byte)error{
    implicit:=p.IsPostgreSQL()&&p.Database==""
    if implicit{p.Database=p.User}
    db,err:=Open(ctx,ProfileTarget(p),password)
    if ctx.Err()==nil&&shouldTryPostgres(implicit,p,err){
        p.Database="postgres";db,err=Open(ctx,ProfileTarget(p),password)
    }
    if err!=nil{return err}
    return db.Close()
}

func(r Runtime)openStartup(ctx context.Context,start *Startup,p janus.Profile,password []byte,prompt trustPrompt)(*sql.DB,janus.Profile,error){
    if !start.ImplicitPostgres||!p.IsPostgreSQL(){return openInteractive(ctx,p,password,prompt)}
    var approved trustDecision
    var fingerprint string
    db,selected,err:=openInteractive(ctx,p,password,func(ctx context.Context,t Target,fp string)trustDecision{
        fingerprint=fp;approved=prompt(ctx,t,fp);return approved
    })
    if start.SelectDatabase&&ctx.Err()==nil&&p.Database!=p.User{
        var failure *ConnectionError
        if errors.As(err,&failure)&&(failure.sqlState=="3D000"||failure.sqlState=="42501"){
            // The previously reachable database may have disappeared or lost CONNECT.
            p.Database=p.User
            return r.openStartup(ctx,start,p,password,prompt)
        }
    }
    if ctx.Err()!=nil||!shouldTryPostgres(start.ImplicitPostgres,p,err){return db,selected,err}

    // Only the database changes. Keep the approved login, ID, TLS and pin.
    next:=p;next.Database="postgres"
    if !start.Pending&&!start.SelectDatabase{
        path,err:=r.Find(ctx,next);if err!=nil{return nil,next,err}
        if path!=""{return nil,next,nil}
    }
    db,selected,err=openInteractive(ctx,next,password,func(ctx context.Context,t Target,fp string)trustDecision{
        if approved!=""&&fp==fingerprint{return approved}
        return prompt(ctx,t,fp)
    })
    if err!=nil{
        var failure *ConnectionError
        if errors.As(err,&failure)&&failure.Code=="connection_failed"{failure.Message="Login role database missing; fallback to postgres failed: "+failure.Message}
    }
    return db,selected,err
}

// Only the interactive owner may ask for a transport exception. No query or
// authentication failure is retried. Each new SQL connection enforces the pin.
func openInteractive(ctx context.Context,p janus.Profile,password []byte,prompt trustPrompt)(*sql.DB,janus.Profile,error){
    target:=ProfileTarget(p)
    db,err:=Open(ctx,target,password)
    if err==nil||target.TLSMode!="auto"||target.CAPEM!=""||ctx.Err()!=nil{return db,p,err}
    var failure *ConnectionError
    if !errors.As(err,&failure){return nil,p,err}
    switch failure.Code{
    case "tls_certificate":
        if failure.fingerprint==""||failure.fingerprint==target.TLSPin{return nil,p,err}
        target.TLSPin=failure.fingerprint
    case "tls_unsupported":
        if target.TLSPin!=""{return nil,p,err}
        target.TLSMode="disabled"
    default:return nil,p,err
    }
    decision:=prompt(ctx,ProfileTarget(p),failure.fingerprint)
    if decision!=trustOnce&&decision!=trustRemember||ctx.Err()!=nil{return nil,p,err}
    db,err=Open(ctx,target,password)
    if err==nil&&decision==trustRemember{
        p.DatabaseTLS=target.TLSMode
        p.DatabaseTLSPin=target.TLSPin
    }
    return db,p,err
}
