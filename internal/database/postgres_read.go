package database

import (
    "context"
    "database/sql"
    "encoding/json"
    "errors"
    "regexp"
    "strconv"
    "strings"
)

func PostgresReadSchema(schema string)bool{
    name:=strings.ToLower(schema)
    return PostgresIdentifier(schema)&&!strings.HasPrefix(name,"pg_")&&name!="information_schema"
}

const pgName="[a-z_][a-z0-9_]{0,62}"
var pgSelect=regexp.MustCompile("(?i)^select\\s+(\\*|count\\(\\*\\)|"+pgName+"(?:\\s*,\\s*"+pgName+")*)\\s+from\\s+(?:("+pgName+")\\.)?("+pgName+")"+
    "(?:\\s+where\\s+("+pgName+")\\s*(=|<>|<=|>=|<|>)\\s*\\$1)?"+
    "(?:\\s+order\\s+by\\s+("+pgName+")(?:\\s+(asc|desc))?)?(?:\\s+limit\\s+([0-9]{1,4}))?$")

func pgQuoted(name string)string{return "\""+name+"\""}

// Reconstruct the statement from a closed grammar. Only the bound argument
// travels as data. Never execute the caller's original SQL on an Agent lease.
func postgresSelect(schema,statement string,args []any)(string,string,error){
    if !PostgresReadSchema(schema)||len(statement)>65536{return "","",readOnlyError}
    for i:=0;i<len(statement);i++{if statement[i]>=128{return "","",readOnlyError}}
    text:=strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(statement),";")))
    if text=="select 1"&&len(args)==0{return "SELECT 1","",nil}
    match:=pgSelect.FindStringSubmatch(text)
    if match==nil||match[2]!=""&&match[2]!=schema{return "","",readOnlyError}
    projection:=match[1]
    if projection!="*"&&projection!="count(*)"{
        names:=strings.Split(projection,",");if len(names)>256{return "","",readOnlyError}
        for i,name:=range names{names[i]=pgQuoted(strings.TrimSpace(name))}
        projection=strings.Join(names,",")
    }
    relation:=pgQuoted(schema)+"."+pgQuoted(match[3])
    q:="SELECT "+projection+" FROM ONLY "+relation
    if match[4]!=""{
        if len(args)!=1{return "","",readOnlyError}
        switch args[0].(type){case nil,string,bool,json.Number,float64:default:return "","",readOnlyError}
        q+=" WHERE "+pgQuoted(match[4])+" "+match[5]+" $1"
    }else if len(args)!=0{return "","",readOnlyError}
    if match[6]!=""{q+=" ORDER BY "+pgQuoted(match[6])+" "+match[7]}
    if match[8]!=""{limit,err:=strconv.Atoi(match[8]);if err!=nil||limit>1000{return "","",readOnlyError};q+=" LIMIT "+strconv.Itoa(limit)}
    return q,match[3],nil
}

func ValidatePostgresRead(schema,statement string,args []any)error{
    _,_,err:=postgresSelect(schema,statement,args);return err
}

func readPostgres(ctx context.Context,conn *sql.Conn,schema,operation,table,statement string,args []any,maxRows int)(ReadResult,error){
    empty:=ReadResult{}
    if !PostgresReadSchema(schema)||maxRows<1||maxRows>1000{return empty,errors.New("invalid_parameters")}
    var err error
    switch operation{
    case "sql.query":
        if table!=""{return empty,errors.New("invalid_parameters")}
        statement,table,err=postgresSelect(schema,statement,args);if err!=nil{return empty,err}
        if len(args)>0{if n,ok:=args[0].(json.Number);ok{args=[]any{n.String()}}}
    case "sql.inspect":
        if table!=""&&!PostgresIdentifier(table)||statement!=""||len(args)!=0{return empty,errors.New("invalid_parameters")}
        statement="SELECT table_name,table_type FROM information_schema.tables WHERE table_schema=$1 AND table_type='BASE TABLE' ORDER BY table_name"
        args=[]any{schema}
        if table!=""{
            statement="SELECT column_name,data_type,is_nullable FROM information_schema.columns WHERE table_schema=$1 AND table_name=$2 ORDER BY ordinal_position"
            args=append(args,table)
        }
    default:return empty,errors.New("unsupported_operation")
    }
    tx,err:=conn.BeginTx(ctx,&sql.TxOptions{ReadOnly:true});if err!=nil{return empty,errors.New("readonly_transaction_unavailable")};defer tx.Rollback()
    if _,err=tx.ExecContext(ctx,"SET LOCAL search_path = pg_catalog");err!=nil{return empty,errors.New("readonly_transaction_unavailable")}
    if operation=="sql.query"&&table!=""{
        relation:=pgQuoted(schema)+"."+pgQuoted(table)
        if _,err=tx.ExecContext(ctx,"LOCK TABLE ONLY "+relation+" IN ACCESS SHARE MODE");err!=nil{return empty,errors.New("base_table_required")}
        var allowed bool
        err=tx.QueryRowContext(ctx,"SELECT c.relkind='r' AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND NOT a.attisdropped AND a.attnum>0 AND a.atttypid>=16384) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2",schema,table).Scan(&allowed)
        if err!=nil||!allowed{return empty,errors.New("base_table_required")}
    }
    return queryReadRows(ctx,tx,statement,args,maxRows)
}
