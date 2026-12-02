package database

import (
    "context"
    "database/sql"
    "encoding/json"
    "errors"
    "strconv"
    "strings"
    "text/scanner"
)

// Writes use one unqualified base table in the natively approved database.
// Values are parameters; UPDATE/DELETE require WHERE. No DDL, routines or batches.
func ValidateWriteQuery(operation,statement string,args []any)(string,error){
    if len(statement)==0||len(statement)>32768||strings.Contains(statement,"--")||strings.Contains(statement,"/*"){return "",readOnlyError}
    var scan scanner.Scanner;scan.Init(strings.NewReader(statement));scan.Mode=scanner.ScanIdents|scanner.ScanInts;scan.Error=func(*scanner.Scanner,string){}
    p:=selectParser{}
    for tok:=scan.Scan();tok!=scanner.EOF;tok=scan.Scan(){v:=scan.TokenText();if len(p.tokens)>=4096||tok!=scanner.Ident&&tok!=scanner.Int&&!strings.Contains("?,()*+-/%=<>!",v){return "",readOnlyError};p.tokens=append(p.tokens,v)}
    if scan.ErrorCount>0{return "",readOnlyError}
    var table string;var err error
    switch operation{
    case "sql.insert":
        if !p.take("INSERT")||!p.take("INTO"){return "",readOnlyError};table,err=p.name();if err!=nil{return "",err}
        if !p.take("("){return "",readOnlyError};columns:=0
        for{if _,err=p.name();err!=nil{return "",err};columns++;if !p.take(","){break}}
        if !p.take(")")||!p.take("VALUES")||!p.take("("){return "",readOnlyError}
        for i:=0;i<columns;i++{if i>0&&!p.take(","){return "",readOnlyError};if !p.take("?"){return "",readOnlyError};p.parameters++}
        if !p.take(")"){return "",readOnlyError}
    case "sql.update":
        if !p.take("UPDATE"){return "",readOnlyError};table,err=p.name();if err!=nil{return "",err};if !p.take("SET"){return "",readOnlyError}
        for{if _,err=p.name();err!=nil{return "",err};if !p.take("=")||!p.take("?"){return "",readOnlyError};p.parameters++;if !p.take(","){break}}
        if !p.take("WHERE"){return "",readOnlyError};if err=p.expr();err!=nil{return "",err}
    case "sql.delete":
        if !p.take("DELETE")||!p.take("FROM"){return "",readOnlyError};table,err=p.name();if err!=nil{return "",err};if !p.take("WHERE"){return "",readOnlyError};if err=p.expr();err!=nil{return "",err}
    default:return "",readOnlyError
    }
    if p.pos!=len(p.tokens)||p.parameters!=len(args){return "",readOnlyError}
    for _,arg:=range args{if _,err:=ValidateReadQuery("SELECT ?",[]any{arg});err!=nil{return "",err}}
    return table,nil
}
func WriteSQL(ctx context.Context,conn *sql.Conn,database,operation,statement string,args []any)(ReadResult,error){
    empty:=ReadResult{}
    if !readName.MatchString(database){return empty,errors.New("invalid_parameters")}
    table,err:=ValidateWriteQuery(operation,statement,args);if err!=nil{return empty,err}
    tx,err:=conn.BeginTx(ctx,nil);if err!=nil{return empty,errors.New("write_failed_not_retried")};defer tx.Rollback()
    var kind,engine string
    err=tx.QueryRowContext(ctx,"SELECT TABLE_TYPE, ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?",database,table).Scan(&kind,&engine)
    if err!=nil||kind!="BASE TABLE"||!strings.EqualFold(engine,"InnoDB"){return empty,errors.New("transactional_table_required")}
    values:=make([]any,len(args));for i,v:=range args{if n,ok:=v.(json.Number);ok{if integer,e:=strconv.ParseInt(string(n),10,64);e==nil{values[i]=integer}else{number,_:=strconv.ParseFloat(string(n),64);values[i]=number}}else{values[i]=v}}
    result,err:=tx.ExecContext(ctx,statement,values...)
    if err!=nil{if rollback:=tx.Rollback();rollback!=nil{return empty,errors.New("write_outcome_unknown_do_not_retry")};return empty,errors.New("write_failed_not_retried")}
    affected,err:=result.RowsAffected();if err!=nil{return empty,errors.New("write_failed_not_retried")}
    if err=tx.Commit();err!=nil{return empty,errors.New("write_outcome_unknown_do_not_retry")}
    return ReadResult{AffectedRows:&affected},nil
}
