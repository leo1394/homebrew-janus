package database

import (
    "context"
    "database/sql"
    "errors"
    "strconv"
    "strings"
    "text/scanner"
)

// A single table-local ALTER action. No table moves, engine changes, expressions,
// foreign keys, routines, external files, or implicit extra statements.
func ValidateAlterQuery(statement string,args []any)(string,error){
    if len(args)!=0||len(statement)==0||len(statement)>32768||strings.Contains(statement,"--")||strings.Contains(statement,"/*"){return "",readOnlyError}
    var scan scanner.Scanner;scan.Init(strings.NewReader(statement));scan.Mode=scanner.ScanIdents|scanner.ScanInts;scan.Error=func(*scanner.Scanner,string){}
    p:=selectParser{}
    for tok:=scan.Scan();tok!=scanner.EOF;tok=scan.Scan(){v:=scan.TokenText();if len(p.tokens)>=4096||tok!=scanner.Ident&&tok!=scanner.Int&&!strings.Contains("(),",v){return "",readOnlyError};p.tokens=append(p.tokens,v)}
    if scan.ErrorCount>0||!p.take("ALTER")||!p.take("TABLE"){return "",readOnlyError}
    table,err:=p.name();if err!=nil{return "",err}
    columnType:=func()error{
        kind:=p.peek();p.pos++
        switch kind{
        case "INT","INTEGER","BIGINT","SMALLINT","TINYINT","TEXT","DATE","DATETIME","TIMESTAMP","BOOLEAN","BOOL","FLOAT","DOUBLE":
        case "VARCHAR","CHAR","VARBINARY","BINARY","DECIMAL":
            if !p.take("("){return readOnlyError};if p.pos>=len(p.tokens){return readOnlyError};n,e:=strconv.ParseUint(p.tokens[p.pos],10,16);if e!=nil||n==0{return readOnlyError};p.pos++
            if kind=="DECIMAL"&&p.take(","){if p.pos>=len(p.tokens){return readOnlyError};if _,e=strconv.ParseUint(p.tokens[p.pos],10,8);e!=nil{return readOnlyError};p.pos++}
            if !p.take(")"){return readOnlyError}
        default:return readOnlyError
        }
        if p.take("NOT"){if !p.take("NULL"){return readOnlyError}}else{p.take("NULL")};return nil
    }
    switch{
    case p.take("ADD"):
        unique:=p.take("UNIQUE")
        if p.take("INDEX"){
            if _,err=p.name();err!=nil{return "",err};if !p.take("("){return "",readOnlyError};for{if _,err=p.name();err!=nil{return "",err};if !p.take(","){break}};if !p.take(")"){return "",readOnlyError}
        }else{if unique{return "",readOnlyError};p.take("COLUMN");if _,err=p.name();err!=nil{return "",err};if err=columnType();err!=nil{return "",err}}
    case p.take("DROP"):
        if !p.take("COLUMN")&&!p.take("INDEX"){return "",readOnlyError};if _,err=p.name();err!=nil{return "",err}
    case p.take("MODIFY"):
        p.take("COLUMN");if _,err=p.name();err!=nil{return "",err};if err=columnType();err!=nil{return "",err}
    case p.take("RENAME"):
        if !p.take("COLUMN"){return "",readOnlyError};if _,err=p.name();err!=nil{return "",err};if !p.take("TO"){return "",readOnlyError};if _,err=p.name();err!=nil{return "",err}
    default:return "",readOnlyError
    }
    if p.pos!=len(p.tokens){return "",readOnlyError};return table,nil
}
func AlterSQL(ctx context.Context,conn *sql.Conn,database,statement string,args []any)(ReadResult,error){
    empty:=ReadResult{};if !readName.MatchString(database){return empty,errors.New("invalid_parameters")}
    table,err:=ValidateAlterQuery(statement,args);if err!=nil{return empty,err}
    var kind string
    if err=conn.QueryRowContext(ctx,"SELECT TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?",database,table).Scan(&kind);err!=nil||kind!="BASE TABLE"{return empty,errors.New("base_table_required")}
    // DDL cannot use the DML rollback promise. Treat any execution failure as
    // requiring outcome inspection, and never automatically reissue it.
    result,err:=conn.ExecContext(ctx,statement);if err!=nil{return empty,errors.New("ddl_outcome_unknown_do_not_retry")}
    affected,err:=result.RowsAffected();if err!=nil{return empty,errors.New("ddl_outcome_unknown_do_not_retry")}
    return ReadResult{AffectedRows:&affected},nil
}
