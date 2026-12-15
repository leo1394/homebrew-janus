package database

import (
    "context"
    "database/sql"
    "errors"

    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func ProfileTarget(p janus.Profile)Target{
    return Target{Host:p.Host,Port:p.Port,User:p.User,Database:p.Database,CAPEM:p.DatabaseCA,TLSMode:p.DatabaseTLS,TLSPin:p.DatabaseTLSPin}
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
