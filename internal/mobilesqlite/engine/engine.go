// Package engine is shared by the Android worker and the local snapshot reader.
package engine

import (
    "context"
    "encoding/hex"
    "encoding/json"
    "errors"
    "net/url"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    db "github.com/ncruces/go-sqlite3"
    _ "github.com/ncruces/go-sqlite3/embed"
)

const (
    MaxSQL = 256 << 10
    MaxResult = 2 << 20
    MaxSnapshot = 64 << 20
    Idle = 15*time.Minute
)

type Request struct {
    Seq int `json:"seq"`
    Op string `json:"op"`
    SQL string `json:"sql,omitempty"`
    ID string `json:"id,omitempty"`
    Identity string `json:"identity,omitempty"`
    Write bool `json:"write,omitempty"`
}
type Cell struct {
    Type string `json:"type"`
    Value string `json:"value,omitempty"`
    Size int `json:"size,omitempty"`
}
type Result struct {
    Columns []string `json:"columns"`
    Rows [][]Cell `json:"rows"`
    Truncated bool `json:"truncated"`
    Changes int64 `json:"changes,omitempty"`
}
type Candidate struct {
    ID string `json:"id"`
    Name string `json:"name"`
    Identity string `json:"identity"`
    Size int64 `json:"size"`
    Digest string `json:"digest,omitempty"`
    Created string `json:"created,omitempty"`
}
type Reply struct {
    Seq int `json:"seq"`
    Error string `json:"error,omitempty"`
    Result Result `json:"result"`
    Files []Candidate `json:"files,omitempty"`
    Bytes int64 `json:"bytes,omitempty"`
}

func Code(err error)string{
    switch {
    case err==nil:return ""
    case errors.Is(err,db.CANTOPEN):return "SQLITE_CANTOPEN"
    case errors.Is(err,db.IOERR):return "SQLITE_IOERR"
    case errors.Is(err,db.CORRUPT):return "SQLITE_CORRUPT"
    case errors.Is(err,db.AUTH),errors.Is(err,db.READONLY):return "SQL_NOT_ALLOWED"
    case errors.Is(err,db.BUSY):return "SQLITE_BUSY"
    case errors.Is(err,db.LOCKED):return "SQLITE_LOCKED"
    case errors.Is(err,db.NOTADB):return "ENCRYPTED_DB_UNSUPPORTED"
    case errors.Is(err,db.INTERRUPT),errors.Is(err,context.DeadlineExceeded):return "QUERY_CANCELLED"
    case errors.Is(err,db.TOOBIG),errors.Is(err,db.NOMEM):return "RESULT_TOO_LARGE"
    default:return "SQLITE_ERROR"
    }
}

func Open(path string,write bool)(*db.Conn,error){
    return open(path,write,false)
}

func OpenSnapshot(path string)(*db.Conn,error){
    parent,err:=filepath.EvalSymlinks(filepath.Dir(path));if err!=nil{return nil,err}
    u:=url.URL{Scheme:"file",Path:filepath.Join(parent,filepath.Base(path)),RawQuery:"immutable=1"}
    return open(u.String(),false,true)
}

func open(path string,write,immutable bool)(*db.Conn,error){
    flags:=db.OPEN_READONLY
    if immutable{flags|=db.OPEN_URI}
    if write{flags=db.OPEN_READWRITE}
    c,err:=db.OpenFlags(path,flags|db.OPEN_NOFOLLOW)
    if err!=nil{return nil,err}
    c.HardHeapLimit(96<<20)
    c.Limit(db.LIMIT_LENGTH,MaxResult)
    c.Limit(db.LIMIT_SQL_LENGTH,MaxSQL)
    c.Limit(db.LIMIT_COLUMN,256)
    c.Limit(db.LIMIT_EXPR_DEPTH,100)
    c.Limit(db.LIMIT_COMPOUND_SELECT,32)
    _,err=c.Config(db.DBCONFIG_DEFENSIVE,true)
    if err==nil{_,err=c.Config(db.DBCONFIG_TRUSTED_SCHEMA,false)}
    if err==nil{err=c.BusyTimeout(750*time.Millisecond)}
    if err==nil{err=c.Exec("PRAGMA temp_store=MEMORY; PRAGMA foreign_keys=ON")}
    if !write&&err==nil{err=c.Exec("PRAGMA query_only=ON")}
    if err!=nil{c.Close();return nil,err}
    return c,nil
}

func authorize(write bool)func(db.AuthorizerActionCode,string,string,string,string)db.AuthorizerReturnCode{
    return func(op db.AuthorizerActionCode,a,b,schema,source string)db.AuthorizerReturnCode{
        if write&&source!=""||schema!=""&&schema!="main"{return db.AUTH_DENY}
        switch op{
        case db.AUTH_READ,db.AUTH_SELECT,db.AUTH_RECURSIVE:return db.AUTH_OK
        case db.AUTH_FUNCTION:
            switch strings.ToLower(b){
            case "count","sum","total","min","max","avg","abs","round","coalesce","ifnull","nullif","length","lower","upper","substr","substring","trim","hex","typeof","date","time","datetime","strftime","like","glob","sqlite_version","group_concat","replace","instr","json_extract":return db.AUTH_OK
            }
        case db.AUTH_PRAGMA:
            switch strings.ToLower(a){
            case "table_info","index_list","index_info":if b!=""{return db.AUTH_OK}
            case "user_version","schema_version":if b==""{return db.AUTH_OK}
            }
        case db.AUTH_INSERT,db.AUTH_UPDATE,db.AUTH_DELETE:
            if write&&schema=="main"&&!strings.HasPrefix(strings.ToLower(a),"sqlite_"){return db.AUTH_OK}
        }
        return db.AUTH_DENY
    }
}

func Query(ctx context.Context,c *db.Conn,sql string,write bool)(Result,error){
    var r Result
    if len(sql)>MaxSQL||strings.ContainsRune(sql,0){return r,db.AUTH}
    ctx,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    defer c.SetInterrupt(c.SetInterrupt(ctx))
    if err:=c.SetAuthorizer(authorize(write));err!=nil{return r,err}
    defer c.SetAuthorizer(nil)
    stmt,tail,err:=c.PrepareFlags(sql,db.PREPARE_NO_VTAB)
    if err!=nil{return r,err}
    if stmt==nil{return r,db.AUTH}
    defer stmt.Close()
    if strings.TrimSpace(tail)!=""||stmt.BindCount()!=0||!stmt.ReadOnly()&&(!write||stmt.ColumnCount()!=0){return r,db.AUTH}
    for i:=0;i<stmt.ColumnCount();i++{r.Columns=append(r.Columns,stmt.ColumnName(i))}
    header,_:=json.Marshal(r.Columns);budget:=MaxResult-len(header)-256
    if budget<0{return r,db.TOOBIG}
    for stmt.Step(){
        if len(r.Rows)>=500{r.Truncated=true;break}
        row:=make([]Cell,len(r.Columns))
        budget-=2
        for i:=range row{
            switch stmt.ColumnType(i){
            case db.NULL:row[i].Type="null"
            case db.INTEGER:row[i]=Cell{Type:"integer",Value:strconv.FormatInt(stmt.ColumnInt64(i),10)}
            case db.FLOAT:row[i]=Cell{Type:"float",Value:strconv.FormatFloat(stmt.ColumnFloat(i),'g',-1,64)}
            case db.TEXT:row[i]=Cell{Type:"text",Value:stmt.ColumnText(i)}
            case db.BLOB:
                b:=stmt.ColumnRawBlob(i)
                row[i]=Cell{Type:"blob",Value:hex.EncodeToString(b[:min(32,len(b))]),Size:len(b)}
            }
            data,_:=json.Marshal(row[i]);budget-=len(data)+1
            if budget<0{r.Truncated=true;return r,nil}
        }
        r.Rows=append(r.Rows,row)
    }
    if err:=stmt.Err();err!=nil{return Result{},err}
    if !stmt.ReadOnly(){r.Changes=c.Changes()}
    return r,nil
}

func Check(ctx context.Context,c *db.Conn)error{
    defer c.SetInterrupt(c.SetInterrupt(ctx))
    s,_,err:=c.Prepare("PRAGMA quick_check(1)")
    if err!=nil{return err}
    defer s.Close()
    if !s.Step()||s.ColumnText(0)!="ok"||s.Step()||s.Err()!=nil{return db.CORRUPT}
    return nil
}
