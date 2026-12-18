package database

import (
    "context"
    "database/sql"
    "encoding/json"
    "errors"
    "regexp"
    "strconv"
    "strings"
    "text/scanner"
)

var readName=regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
var readFrom=regexp.MustCompile(`(?i)\bFROM\s+[A-Za-z_][A-Za-z0-9_]*`)
var readOnlyError=errors.New("sql_not_supported")
type selectParser struct{tokens []string;pos int;parameters int;depth int}
func(p *selectParser)peek()string{if p.pos==len(p.tokens){return ""};return strings.ToUpper(p.tokens[p.pos])}
func(p *selectParser)take(s string)bool{if p.peek()==s{p.pos++;return true};return false}
func(p *selectParser)name()(string,error){if p.pos==len(p.tokens){return "",readOnlyError};v:=p.tokens[p.pos];if !readName.MatchString(v)||reserved[strings.ToUpper(v)]{return "",readOnlyError};p.pos++;return v,nil}
var reserved=map[string]bool{"SELECT":true,"FROM":true,"WHERE":true,"GROUP":true,"BY":true,"HAVING":true,"ORDER":true,"LIMIT":true,"AS":true,"ASC":true,"DESC":true,"AND":true,"OR":true,"NOT":true,"IS":true,"NULL":true,"IN":true,"LIKE":true,"BETWEEN":true,"TRUE":true,"FALSE":true,"DISTINCT":true,"DIV":true,"MOD":true}
var readFunctions=map[string]bool{"COUNT":true,"SUM":true,"AVG":true,"MIN":true,"MAX":true,"COALESCE":true,"LOWER":true,"UPPER":true,"LENGTH":true,"ROUND":true,"ABS":true}
func(p *selectParser)atom()error{
    p.depth++;defer func(){p.depth--}();if p.depth>32{return readOnlyError}
    if p.take("NOT")||p.take("-")||p.take("+"){return p.atom()}
    if p.take("("){if err:=p.expr();err!=nil{return err};if !p.take(")"){return readOnlyError};return nil}
    if p.take("?"){p.parameters++;return nil}
    if p.take("NULL")||p.take("TRUE")||p.take("FALSE"){return nil}
    if p.pos<len(p.tokens){if _,err:=strconv.ParseUint(p.tokens[p.pos],10,64);err==nil{p.pos++;return nil}}
    name,err:=p.name();if err!=nil{return err}
    if !p.take("("){return nil}
    if !readFunctions[strings.ToUpper(name)]{return readOnlyError}
    if p.take("*"){if !strings.EqualFold(name,"COUNT")||!p.take(")"){return readOnlyError};return nil}
    if err:=p.expr();err!=nil{return err};for p.take(","){if err:=p.expr();err!=nil{return err}}
    if !p.take(")"){return readOnlyError};return nil
}
func(p *selectParser)expr()error{
    if err:=p.atom();err!=nil{return err}
    for{
        switch p.peek(){
        case "+","-","*","/","%","=","<",">","!":
            op:=p.peek();p.pos++;if op=="<"||op==">"||op=="!"{if !p.take("=")&&op=="!"{return readOnlyError};if op=="<"{p.take(">")}}
        case "AND","OR","LIKE":p.pos++
        case "IS":p.pos++;p.take("NOT");if !p.take("NULL"){return readOnlyError};continue
        default:return nil
        }
        if err:=p.atom();err!=nil{return err}
    }
}
// Deliberately a small grammar, not a prefix/keyword blacklist. No quoted SQL
// literals, comments, subqueries, joins, variables or routines.
// FROM may name database.table; qualified routines remain forbidden.
// Values use placeholders; identifiers are restricted to simple ASCII names.
func ValidateReadQuery(statement string,args []any)(string,error){
    if strings.Contains(statement,"--")||strings.Contains(statement,"/*")||len(statement)==0||len(statement)>32768{return "",readOnlyError}
    var s scanner.Scanner;s.Init(strings.NewReader(statement));s.Mode=scanner.ScanIdents|scanner.ScanInts;s.Error=func(*scanner.Scanner,string){}
    p:=selectParser{}
    for tok:=s.Scan();tok!=scanner.EOF;tok=s.Scan(){v:=s.TokenText();if len(p.tokens)>=4096{return "",readOnlyError};if tok!=scanner.Ident&&tok!=scanner.Int&&!strings.Contains("?.,()*+-/%=<>!",v){return "",readOnlyError};p.tokens=append(p.tokens,v)}
    if s.ErrorCount>0||!p.take("SELECT"){return "",readOnlyError};p.take("DISTINCT")
    if !p.take("*"){for{if err:=p.expr();err!=nil{return "",err};if p.take("AS"){if _,err:=p.name();err!=nil{return "",err}};if !p.take(","){break}}}
    table:="";var err error
    if p.take("FROM"){table,err=p.name();if err!=nil{return "",err};if p.take("."){name,e:=p.name();if e!=nil{return "",e};table+="."+name}}
    if p.take("WHERE"){if err=p.expr();err!=nil{return "",err}}
    if p.take("GROUP"){if !p.take("BY"){return "",readOnlyError};for{if _,err=p.name();err!=nil{return "",err};if !p.take(","){break}}}
    if p.take("HAVING"){if err=p.expr();err!=nil{return "",err}}
    if p.take("ORDER"){if !p.take("BY"){return "",readOnlyError};for{if _,err=p.name();err!=nil{return "",err};if !p.take("ASC"){p.take("DESC")};if !p.take(","){break}}}
    if p.take("LIMIT"){if p.pos==len(p.tokens){return "",readOnlyError};if _,err=strconv.ParseUint(p.tokens[p.pos],10,32);err!=nil{return "",readOnlyError};p.pos++}
    if p.pos!=len(p.tokens)||p.parameters!=len(args){return "",readOnlyError}
    for _,arg:=range args{switch v:=arg.(type){case nil,bool,string:case json.Number:if _,err:=strconv.ParseInt(string(v),10,64);err!=nil{if _,err:=strconv.ParseFloat(string(v),64);err!=nil{return "",readOnlyError}};default:return "",readOnlyError}}
    return table,nil
}

type ReadResult struct{Columns []string `json:"columns"`;Types []string `json:"types"`;Rows [][]*string `json:"rows"`;RowCount int `json:"rowCount"`;Truncated bool `json:"truncated"`;AffectedRows *int64 `json:"affectedRows,omitempty"`}
func ReadSQL(ctx context.Context,conn *sql.Conn,database,operation,table,statement string,args []any,maxRows int)(ReadResult,error){
    empty:=ReadResult{}
    if database!=""&&!readName.MatchString(database)||maxRows<1||maxRows>1000{return empty,errors.New("invalid_parameters")}
    if operation=="sql.query"{var err error;table,err=ValidateReadQuery(statement,args);if err!=nil{return empty,err};if parts:=strings.Split(table,".");len(parts)==2{database,table=parts[0],parts[1]}else if table!=""&&database!=""{statement=readFrom.ReplaceAllString(statement,"FROM "+database+"."+table)};if table!=""&&database==""{return empty,errors.New("invalid_parameters")}}else if operation=="sql.inspect"{
        if table!=""&&!readName.MatchString(table){return empty,errors.New("invalid_parameters")}
        if database==""{if table!=""{return empty,errors.New("invalid_parameters")};statement="SELECT TABLE_SCHEMA, TABLE_NAME, TABLE_TYPE FROM information_schema.TABLES ORDER BY TABLE_SCHEMA, TABLE_NAME";args=nil}else if table==""{statement="SELECT TABLE_NAME, TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? ORDER BY TABLE_NAME";args=[]any{database}}else{statement="SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=? AND TABLE_NAME=? ORDER BY ORDINAL_POSITION";args=[]any{database,table}}
    }else{return empty,errors.New("unsupported_operation")}
    tx,err:=conn.BeginTx(ctx,&sql.TxOptions{ReadOnly:true});if err!=nil{return empty,errors.New("readonly_transaction_unavailable")};defer tx.Rollback()
    if operation=="sql.query"&&table!=""{
        var kind string
        if err:=tx.QueryRowContext(ctx,"SELECT TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?",database,table).Scan(&kind);err!=nil||kind!="BASE TABLE"{return empty,errors.New("base_table_required")}
    }
    values:=make([]any,len(args));for i,v:=range args{if n,ok:=v.(json.Number);ok{if integer,err:=strconv.ParseInt(string(n),10,64);err==nil{values[i]=integer}else{number,_:=strconv.ParseFloat(string(n),64);values[i]=number}}else{values[i]=v}}
    return queryReadRows(ctx,tx,statement,values,maxRows)
}
func queryReadRows(ctx context.Context,tx *sql.Tx,statement string,values []any,maxRows int)(ReadResult,error){
    empty:=ReadResult{}
    rows,err:=tx.QueryContext(ctx,statement,values...);if err!=nil{return empty,errors.New("sql_failed_not_retried")};defer rows.Close()
    cols,err:=rows.Columns();if err!=nil||len(cols)>1024{return empty,errors.New("result_limit_exceeded")}
    types,err:=rows.ColumnTypes();if err!=nil{return empty,errors.New("result_decode_failed")}
    result:=ReadResult{Columns:cols,Types:[]string{},Rows:[][]*string{}};for _,t:=range types{result.Types=append(result.Types,t.DatabaseTypeName())}
    size:=0
    for rows.Next(){if len(result.Rows)>=maxRows{return empty,errors.New("result_limit_exceeded")};v:=make([]sql.NullString,len(cols));dest:=make([]any,len(cols));for i:=range v{dest[i]=&v[i]};if rows.Scan(dest...)!=nil{return empty,errors.New("result_decode_failed")};row:=make([]*string,len(cols));for i,x:=range v{if x.Valid{value:=x.String;row[i]=&value;size+=len(value)}};if size>1<<20{return empty,errors.New("result_limit_exceeded")};result.Rows=append(result.Rows,row)}
    if rows.Err()!=nil{return empty,errors.New("query_interrupted_partial_results_discarded")}
    result.RowCount=len(result.Rows);encoded,err:=json.Marshal(result);if err!=nil||len(encoded)>1<<20{return empty,errors.New("result_limit_exceeded")}
    if err=rows.Close();err!=nil{return empty,errors.New("query_interrupted_partial_results_discarded")}
    if err=tx.Rollback();err!=nil&&err!=sql.ErrTxDone{return empty,errors.New("transaction_cleanup_failed")}
    return result,nil
}
