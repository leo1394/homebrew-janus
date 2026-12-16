package database

import (
    "context"
    "database/sql"
    "database/sql/driver"
    "encoding/json"
    "errors"
    "io"
    "reflect"
    "strings"
    "testing"
)

func TestReadQueryGrammar(t *testing.T){
    for _,q:=range []string{"SELECT * FROM other.orders WHERE id = ?", "SELECT ? AS result","SELECT COUNT(*) FROM orders WHERE status = ?","SELECT status, COUNT(*) AS total FROM orders WHERE status != ? GROUP BY status HAVING COUNT(*) > 1 ORDER BY total DESC LIMIT 100","SELECT ABS(-1), COALESCE(?, NULL)","SELECT * FROM orders WHERE (status = ?) AND id > 1"}{if _,err:=ValidateReadQuery(q,[]any{"value"});err!=nil{t.Errorf("valid query rejected %s",q)}}
    for _,q:=range []string{"DELETE FROM orders","SELECT 1; DROP TABLE orders","SELECT * FROM `other`.`orders`","SELECT * FROM (SELECT * FROM other.orders) x","SELECT load_file(?)","SELECT sleep(?)","SELECT custom_udf(?)","SELECT schema.fn(?)","SELECT @x := ?","SELECT @@version","SELECT * INTO OUTFILE ? FROM orders","SELECT * FROM orders FOR UPDATE","SELECT * FROM orders LOCK IN SHARE MODE","SELECT /*!50000 SQL_NO_CACHE */ 1","SELECT 1-- 2","SELECT 1 # comment","SELECT * FROM orders JOIN other ON 1=1","WITH x AS (SELECT 1) SELECT * FROM x","CALL proc(?)","SELECT 'literal'","SELECT * FROM orders UNION SELECT * FROM secrets"}{if _,err:=ValidateReadQuery(q,[]any{"value"});err==nil{t.Errorf("unsafe query accepted %s",q)}}
    if _,err:=ValidateReadQuery("SELECT ?",nil);err==nil{t.Fatal("parameter count not enforced")}
    if _,err:=ValidateReadQuery("SELECT ?",[]any{map[string]any{"x":1}});err==nil{t.Fatal("object parameter accepted")}
    if _,err:=ValidateReadQuery("SELECT "+strings.Repeat("(",40)+"1"+strings.Repeat(")",40),nil);err==nil{t.Fatal("depth limit missing")}
}

type readFixture struct{grants []string;kind string;rowCount int;readOnly bool;rolledBack bool;queries []string;args []driver.NamedValue;metadataArgs []driver.NamedValue;failure bool;entered chan struct{};stopped chan struct{}}
type readConnector struct{f *readFixture}
func(c readConnector)Connect(context.Context)(driver.Conn,error){return &readConn{f:c.f},nil}
func(c readConnector)Driver()driver.Driver{return testDriver{}}
type readConn struct{f *readFixture}
func(c *readConn)Prepare(string)(driver.Stmt,error){return nil,errors.New("unexpected prepare")}
func(c *readConn)Close()error{return nil}
func(c *readConn)Begin()(driver.Tx,error){return nil,errors.New("must specify read only")}
func(c *readConn)BeginTx(_ context.Context,o driver.TxOptions)(driver.Tx,error){c.f.readOnly=o.ReadOnly;return readTx{c.f},nil}
type readTx struct{f *readFixture}
func(t readTx)Commit()error{return errors.New("unexpected commit")}
func(t readTx)Rollback()error{t.f.rolledBack=true;return nil}
type readRows struct{values []string;index int}
func(r *readRows)Columns()[]string{return []string{"value"}}
func(r *readRows)Close()error{return nil}
func(r *readRows)Next(dest []driver.Value)error{if r.index==len(r.values){return io.EOF};dest[0]=r.values[r.index];r.index++;return nil}
func(c *readConn)QueryContext(ctx context.Context,q string,args []driver.NamedValue)(driver.Rows,error){
    c.f.queries=append(c.f.queries,q)
    if q=="SHOW GRANTS FOR CURRENT_USER"||q=="SHOW GRANTS"{return &readRows{values:c.f.grants},nil}
    if strings.HasPrefix(q,"SELECT TABLE_TYPE"){c.f.metadataArgs=args;return &readRows{values:[]string{c.f.kind}},nil}
    if c.f.entered!=nil{close(c.f.entered);<-ctx.Done();close(c.f.stopped);return nil,ctx.Err()}
    c.f.args=args;if c.f.failure{return nil,errors.New("private server diagnostic")};values:=[]string{};for i:=0;i<c.f.rowCount;i++{values=append(values,"fixture")};return &readRows{values:values},nil
}
func TestReadExecutionBoundaries(t *testing.T){
    for _,grants:=range [][]string{{"GRANT SELECT ON *.* TO fixture"},{"GRANT ALL PRIVILEGES ON test.* TO fixture"},{"GRANT SELECT, FILE ON *.* TO fixture"},{"GRANT role TO fixture"},{"GRANT SELECT ON *.* TO fixture WITH GRANT OPTION"}}{
        f:=&readFixture{grants:grants,kind:"BASE TABLE",rowCount:1};db:=sql.OpenDB(readConnector{f});conn,err:=db.Conn(context.Background());if err!=nil{t.Fatal(err)}
        result,err:=ReadSQL(context.Background(),conn,"test","sql.query","","SELECT value FROM orders WHERE id = ?",[]any{json.Number("42")},10)
        {
            if err!=nil||result.RowCount!=1||!f.readOnly||!f.rolledBack{t.Fatalf("query/readonly/rollback failed %v",err)}
            if len(f.args)!=1{t.Fatal("binding absent")}
        }
        conn.Close();db.Close()
    }
    for _,kind:=range []string{"VIEW","BASE TABLE"}{f:=&readFixture{grants:[]string{"GRANT SELECT ON test.* TO fixture"},kind:kind,rowCount:2};db:=sql.OpenDB(readConnector{f});conn,_:=db.Conn(context.Background());r,err:=ReadSQL(context.Background(),conn,"test","sql.query","","SELECT * FROM orders",nil,1);if err==nil||len(r.Rows)!=0||!f.rolledBack{t.Fatal("view/oversized result escaped")};conn.Close();db.Close()}
}
func TestMetadataBoundToApprovedSchema(t *testing.T){
    f:=&readFixture{grants:[]string{"GRANT SELECT ON test.* TO fixture"},rowCount:1};db:=sql.OpenDB(readConnector{f});defer db.Close();conn,_:=db.Conn(context.Background());defer conn.Close()
    _,err:=ReadSQL(context.Background(),conn,"test","sql.inspect","orders","",nil,10)
    if err!=nil||!reflect.DeepEqual(f.args,[]driver.NamedValue{{Ordinal:1,Value:"test"},{Ordinal:2,Value:"orders"}}){t.Fatal("metadata scope not bound",err)}
}

func TestReadQualifiedTableUsesMatchingSchema(t *testing.T){
    f:=&readFixture{kind:"BASE TABLE",rowCount:1};db:=sql.OpenDB(readConnector{f});defer db.Close();conn,_:=db.Conn(context.Background());defer conn.Close()
    _,err:=ReadSQL(context.Background(),conn,"","sql.query","","SELECT * FROM other_db.orders",nil,10)
    if err!=nil{t.Fatal(err)}
    if !reflect.DeepEqual(f.metadataArgs,[]driver.NamedValue{{Ordinal:1,Value:"other_db"},{Ordinal:2,Value:"orders"}}){t.Fatal("qualified table checked against wrong schema")}
    if _,err=ReadSQL(context.Background(),conn,"","sql.query","","SELECT * FROM orders",nil,10);err==nil{t.Fatal("missing default database admitted")}
    _,err=ReadSQL(context.Background(),conn,"","sql.inspect","","",nil,10);if err!=nil||len(f.args)!=0{t.Fatal("all accessible table metadata failed",err)}
}
