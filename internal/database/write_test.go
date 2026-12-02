package database

import (
    "context"
    "database/sql"
    "database/sql/driver"
    "errors"
    "io"
    "strings"
    "testing"
)

func TestWriteGrammarAndDatabaseBoundary(t *testing.T){
    for _,c:=range []struct{op,sql string;n int}{{"sql.insert","INSERT INTO tasks (id, status) VALUES (?, ?)",2},{"sql.update","UPDATE tasks SET status = ? WHERE id = ?",2},{"sql.delete","DELETE FROM tasks WHERE id = ?",1}}{
        args:=make([]any,c.n);if table,err:=ValidateWriteQuery(c.op,c.sql,args);err!=nil||table!="tasks"{t.Fatal(c.sql,err)}
    }
    for _,q:=range []string{"UPDATE other.tasks SET status = ? WHERE id = ?","UPDATE tasks SET status = ?","UPDATE tasks SET status = ? WHERE id = ?; DELETE FROM tasks","UPDATE tasks SET status = ? WHERE id = (SELECT id FROM secrets)","UPDATE tasks SET status = ? WHERE custom_udf(?) = 1","UPDATE tasks SET status = ? WHERE id = ? -- comment"}{if _,err:=ValidateWriteQuery("sql.update",q,[]any{nil,nil});err==nil{t.Fatal("unsafe write accepted",q)}}
    if _,err:=ValidateWriteQuery("sql.delete","DELETE FROM tasks",nil);err==nil{t.Fatal("unbounded delete accepted")}
    if _,err:=ValidateWriteQuery("sql.insert","INSERT INTO tasks (id) VALUES (?)",nil);err==nil{t.Fatal("parameter mismatch accepted")}
}

type writeFixture struct{engine string;commitFail bool;execFail bool;execs,commits,rollbacks int}
type writeConnector struct{f *writeFixture}
func(c writeConnector)Connect(context.Context)(driver.Conn,error){return &writeConn{c.f},nil}
func(c writeConnector)Driver()driver.Driver{return testDriver{}}
type writeConn struct{f *writeFixture}
func(c *writeConn)Prepare(string)(driver.Stmt,error){return nil,errors.New("unexpected prepare")}
func(c *writeConn)Close()error{return nil}
func(c *writeConn)Begin()(driver.Tx,error){return writeTx{c.f},nil}
func(c *writeConn)BeginTx(context.Context,driver.TxOptions)(driver.Tx,error){return writeTx{c.f},nil}
func(c *writeConn)QueryContext(_ context.Context,q string,args []driver.NamedValue)(driver.Rows,error){
    if len(args)!=2||args[0].Value!="approved_db"||args[1].Value!="tasks"{return nil,errors.New("incorrect database binding")}
    if strings.HasPrefix(q,"SELECT TABLE_TYPE FROM"){return &readRows{values:[]string{"BASE TABLE"}},nil}
    return &writeRows{engine:c.f.engine},nil
}
func(c *writeConn)ExecContext(_ context.Context,q string,args []driver.NamedValue)(driver.Result,error){c.f.execs++;if c.f.execFail{return nil,errors.New("private server detail")};return driver.RowsAffected(1),nil}
type writeTx struct{f *writeFixture}
func(t writeTx)Commit()error{t.f.commits++;if t.f.commitFail{return errors.New("connection lost")};return nil}
func(t writeTx)Rollback()error{t.f.rollbacks++;return nil}
type writeRows struct{engine string;done bool}
func(r *writeRows)Columns()[]string{return []string{"TABLE_TYPE","ENGINE"}}
func(r *writeRows)Close()error{return nil}
func(r *writeRows)Next(v []driver.Value)error{if r.done{return io.EOF};r.done=true;v[0]="BASE TABLE";v[1]=r.engine;return nil}
func TestWriteCommitRollbackAndNoRetry(t *testing.T){
    for _,c:=range []struct{f writeFixture;errorCode string;execs,commits int}{{writeFixture{engine:"InnoDB"},"",1,1},{writeFixture{engine:"MyISAM"},"transactional_table_required",0,0},{writeFixture{engine:"InnoDB",execFail:true},"write_failed_not_retried",1,0},{writeFixture{engine:"InnoDB",commitFail:true},"write_outcome_unknown_do_not_retry",1,1}}{
        f:=c.f;db:=sql.OpenDB(writeConnector{&f});conn,err:=db.Conn(context.Background());if err!=nil{t.Fatal(err)}
        result,err:=WriteSQL(context.Background(),conn,"approved_db","sql.update","UPDATE tasks SET status = ? WHERE id = ?",[]any{"done","fixture"})
        if c.errorCode==""{if err!=nil||result.AffectedRows==nil||*result.AffectedRows!=1{t.Fatal(result,err)}}else if err==nil||err.Error()!=c.errorCode{t.Fatal("incorrect failure",err)}
        if f.execs!=c.execs||f.commits!=c.commits{t.Fatal("write retried or committed incorrectly",f)}
        if c.commits==0&&f.rollbacks!=1{t.Fatal("rollback missing",f)}
        conn.Close();db.Close()
    }
}

func TestAlterExecutesOnceWithoutRollbackPromise(t *testing.T){
    for _,failure:=range []bool{false,true}{
        f:=&writeFixture{engine:"InnoDB",execFail:failure};db:=sql.OpenDB(writeConnector{f});conn,err:=db.Conn(context.Background());if err!=nil{t.Fatal(err)}
        _,err=AlterSQL(context.Background(),conn,"approved_db","ALTER TABLE tasks ADD COLUMN note TEXT",nil)
        if failure{if err==nil||err.Error()!="ddl_outcome_unknown_do_not_retry"{t.Fatal("DDL outcome misreported",err)}}else if err!=nil{t.Fatal(err)}
        if f.execs!=1||f.commits!=0||f.rollbacks!=0{t.Fatal("DDL retried or transaction wrapper used",f)}
        conn.Close();db.Close()
    }
}
