package database

import (
    "context"
    "errors"
    "regexp"
    "time"

    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
)

var pgIdentifier=regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,62}$")
func PostgresIdentifier(name string)bool{return pgIdentifier.MatchString(name)}
func PostgresProfileKey(db,schema,table string)string{
    key:="postgresql:"+db+":"
    if schema==""{return key+"*"}
    if table!=""{return key+schema+"."+table}
    return key+schema
}

// Observe effective grants on visible objects. RLS, column grants and schema
// usage are separate from server read-only status and Janus authorizations.
func postgresAccess(objects Result,readOnly string)Access{
    a:=Access{Mode:"unknown",Limited:true,ServerReadOnly:readOnly}
    if objects.Truncated||len(objects.Rows)==0{return a}
    grant:=[4]bool{}
    for _,row:=range objects.Rows{
        if len(row)!=11{return a}
        for i:=3;i<len(row);i++{if row[i]==nil||(*row[i]!="t"&&*row[i]!="f"){return a}}
        if *row[3]=="f"{continue}
        for i:=range grant{if *row[4+i]=="t"||i<3&&*row[8+i]=="t"{grant[i]=true}}
    }
    for i,op:=range []string{"SELECT","INSERT","UPDATE","DELETE"}{if grant[i]{a.Operations=append(a.Operations,op)}}
    write:=grant[1]||grant[2]||grant[3]
    switch{case grant[0]&&write:a.Mode="read-write";case grant[0]:a.Mode="read-only";case write:a.Mode="write-only";default:a.Mode="none"}
    return a
}

func(s *Sessions)collectPostgresProfile(ctx context.Context,db,schema,table string)(deviceprofile.Section,error){
    source:="postgresql.pg_catalog"
    fail:=func(msg string)(deviceprofile.Section,error){return deviceprofile.Failure(source,msg),errors.New(msg)}
    if db!=s.profile.Database||schema!=""&&!PostgresIdentifier(schema)||table!=""&&(schema==""||!PostgresIdentifier(table)){return fail("invalid PostgreSQL scope")}
    request,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    session,err:=s.Open(request);if err!=nil{return fail("metadata session unavailable")};defer s.Close(session.ID)
    // All interpolated names are restricted identifiers, never raw SQL.
    filter:=" WHERE n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname !~ '^pg_'"
    if schema!=""{filter=" WHERE n.nspname='"+schema+"'"}
    queries:=map[string]string{
        "server":"SELECT current_setting('server_version') AS version, current_database() AS database, current_user AS role, current_schema() AS schema, current_setting('transaction_read_only') AS transaction_read_only, has_database_privilege(current_database(),'CONNECT') AS connect, ssl, version AS tls_version FROM (SELECT pg_backend_pid() AS backend) me LEFT JOIN pg_catalog.pg_stat_ssl ON pid=me.backend",
        "schemas":"SELECT n.nspname AS schema, has_schema_privilege(n.oid,'USAGE') AS usage, has_schema_privilege(n.oid,'CREATE') AS create_allowed FROM pg_catalog.pg_namespace n"+filter+" ORDER BY 1 LIMIT 1001",
    }
    if table!=""{
        filter+=" AND c.relname='"+table+"'"
        queries["columns"]="SELECT a.attname AS name, format_type(a.atttypid,a.atttypmod) AS type, a.attnotnull AS not_null, has_column_privilege(c.oid,a.attnum,'SELECT') AS can_select, has_column_privilege(c.oid,a.attnum,'INSERT') AS can_insert, has_column_privilege(c.oid,a.attnum,'UPDATE') AS can_update FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid"+filter+" AND a.attnum>0 AND NOT a.attisdropped AND has_schema_privilege(n.oid,'USAGE') AND has_column_privilege(c.oid,a.attnum,'SELECT,INSERT,UPDATE,REFERENCES') ORDER BY a.attnum LIMIT 1001"
    }
    queries["tables"]="SELECT n.nspname AS schema,c.relname AS name,row_security_active(c.oid) AS rls_active,has_schema_privilege(n.oid,'USAGE') AS usage,has_table_privilege(c.oid,'SELECT') AS can_select,has_table_privilege(c.oid,'INSERT') AS can_insert,has_table_privilege(c.oid,'UPDATE') AS can_update,has_table_privilege(c.oid,'DELETE') AS can_delete,has_any_column_privilege(c.oid,'SELECT') AS column_select,has_any_column_privilege(c.oid,'INSERT') AS column_insert,has_any_column_privilege(c.oid,'UPDATE') AS column_update FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace"+filter+" AND c.relkind IN ('r','p') AND (has_any_column_privilege(c.oid,'SELECT,INSERT,UPDATE,REFERENCES') OR has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER') OR pg_has_role(c.relowner,'USAGE')) ORDER BY 1,2 LIMIT 1001"
    data:=map[string]any{"database":db,"schema":schema,"table":table}
    readOnly:="unknown";var objects Result
    for key,q:=range queries{
        result,err:=s.Query(request,session.ID,q);if err!=nil{return fail("PostgreSQL metadata unavailable")}
        if key=="server"&&len(result.Rows)==1&&len(result.Rows[0])>=5&&result.Rows[0][4]!=nil{readOnly=*result.Rows[0][4]}
        if key=="tables"{objects=result}
        data[key]=result
    }
    data["access"]=postgresAccess(objects,readOnly)
    if s.authorize!=nil&&s.authorize()!=nil||s.admit!=nil&&s.admit()!=nil||!s.Accepting(){return fail("metadata authorization ended")}
    return deviceprofile.Observation(source,"ok",data,15*time.Minute),nil
}
