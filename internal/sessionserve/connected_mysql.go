package sessionserve

import (
    "context"
    "errors"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

type connectedBackend struct{client *database.Client;path,id,schema string;profile janus.Profile;writer *sqlBackend}
func openConnectedBackend(ctx context.Context,s store.Store,p janus.Profile,schema string)(*connectedBackend,error){
    provider:="mysql";if p.IsPostgreSQL(){provider="postgresql"}
    if schema==""{schema=p.Database}
    check,cancel:=context.WithTimeout(ctx,3*time.Second);defer cancel()
    path,err:=(database.Runtime{Store:s}).Find(check,p);if err!=nil||path==""{return nil,errors.New(provider+"_connection_required")}
    c,err:=database.Dial(check,path);if err!=nil{return nil,errors.New(provider+"_connection_required")}
    status,err:=c.Call(check,database.Request{Method:"status"});if err!=nil||!status.Accepting||status.DeviceID!=p.ID||status.Binding!=database.Binding(p){c.Close();return nil,errors.New(provider+"_connection_required")}
    if status.ReadAccessVersion!=1{c.Close();return nil,errors.New(provider+"_owner_upgrade_required")}
    request:=database.Request{Method:"read-open"};if p.IsPostgreSQL(){request.Database=p.Database;request.Schema=schema}
    opened,err:=c.Call(check,request);if err!=nil||opened.Session==nil{c.Close();return nil,errors.New(provider+"_connection_required")}
    return &connectedBackend{client:c,path:path,id:opened.Session.ID,schema:schema,profile:p},nil
}
func(b *connectedBackend)Execute(ctx context.Context,e execution)(database.ReadResult,error){
    if e.Operation=="sql.query"||e.Operation=="sql.inspect"{
        db,schema:=b.schema,"";if b.profile.IsPostgreSQL(){db,schema=b.profile.Database,b.schema}
        r,err:=b.client.Call(ctx,database.Request{Method:"read",SessionID:b.id,Operation:e.Operation,Database:db,Schema:schema,Table:e.Table,SQL:e.SQL,Args:e.Args,MaxRows:e.MaxRows,Timeout:e.Timeout})
        if err!=nil{return database.ReadResult{},err};if r.ReadResult==nil{return database.ReadResult{},errors.New("operation_failed")};return *r.ReadResult,nil
    }
    if b.writer==nil{return database.ReadResult{},errors.New("scope_denied")}
    if _,err:=b.client.Call(ctx,database.Request{Method:"read-status",SessionID:b.id});err!=nil{return database.ReadResult{},errors.New("authorization_ended")}
    result,err:=b.writer.Execute(ctx,e);if err==nil{_,touchErr:=b.client.Call(ctx,database.Request{Method:"read-touch",SessionID:b.id});if touchErr!=nil{return database.ReadResult{},errors.New("write_outcome_unknown_do_not_retry")}};return result,err
}
func(b *connectedBackend)Live(ctx context.Context)bool{
    check,cancel:=context.WithTimeout(ctx,time.Second);defer cancel()
    c,err:=database.Dial(check,b.path);if err!=nil{return false};defer c.Close()
    r,err:=c.Call(check,database.Request{Method:"status"});if err!=nil||!r.Accepting||r.DeviceID!=b.profile.ID||r.Binding!=database.Binding(b.profile){return false}
    r,err=c.Call(check,database.Request{Method:"list"});if err!=nil{return false};for _,v:=range r.Sessions{if v.ID==b.id&&v.State=="active"{return true}};return false
}
func(b *connectedBackend)Close(){b.client.Close();if b.writer!=nil{b.writer.Close()}}
