package engine

import (
    "context"
    "path/filepath"
    "testing"

    db "github.com/ncruces/go-sqlite3"
)

func fixture(t *testing.T)string{
    t.Helper()
    path:=filepath.Join(t.TempDir(),"app.sqlite")
    c,err:=db.Open(path);if err!=nil{t.Fatal(err)}
    t.Cleanup(func(){c.Close()})
    if err=c.Exec("PRAGMA journal_mode=wal;CREATE TABLE t(id INTEGER PRIMARY KEY, v TEXT);INSERT INTO t VALUES (1,'demo');");err!=nil{t.Fatal(err)}
    path,err=filepath.EvalSymlinks(path);if err!=nil{t.Fatal(err)}
    return path
}
func TestReadPolicy(t *testing.T){
    path:=fixture(t)
    c,err:=Open(path,false);if err!=nil{t.Fatal(err)};defer c.Close()
    for _,q:=range []string{"UPDATE t SET v='x'","WITH x AS (SELECT 1) DELETE FROM t","SELECT 1; SELECT 2","PRAGMA query_only=OFF","PRAGMA writable_schema=1","ATTACH ':memory:' AS x","SELECT load_extension('file')","SELECT readfile('test')","CREATE TEMP TABLE bad(a)","VACUUM","SELECT 1\x00;DELETE FROM t"}{
        if _,err:=Query(context.Background(),c,q,false);err==nil{t.Errorf("allowed %s",q)}
    }
    r,err:=Query(context.Background(),c,"SELECT v,v,9223372036854775807,NULL,x'00ff' FROM t",false)
    if err!=nil||len(r.Rows)!=1||r.Rows[0][2].Value!="9223372036854775807"||r.Rows[0][3].Type!="null"||r.Rows[0][4].Size!=2{t.Fatalf("typed query: %v %v",r,err)}
    r,err=Query(context.Background(),c,"WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<600) SELECT x FROM n",false)
    if err!=nil||!r.Truncated||len(r.Rows)!=500{t.Fatalf("limit: %d %v",len(r.Rows),err)}
}
func TestOnlineBackup(t *testing.T){
    path:=fixture(t)
    c,err:=Open(path,false);if err!=nil{t.Fatal(err)};defer c.Close()
    copy:=filepath.Join(t.TempDir(),"snapshot")
    if err=c.Backup("main",copy);err!=nil{t.Fatal("backup",err)}
    snap,err:=OpenSnapshot(copy);if err!=nil{t.Fatal("open",err)};defer snap.Close()
    if err=Check(context.Background(),snap);err!=nil{t.Fatal("check",err)}
    r,err:=Query(context.Background(),snap,"SELECT v FROM t",false)
    if err!=nil||len(r.Rows)!=1||r.Rows[0][0].Value!="demo"{t.Fatal("missing WAL row",err)}
}

func TestRestrictedWrites(t *testing.T){
    path:=fixture(t)
    c,err:=Open(path,true);if err!=nil{t.Fatal(err)};defer c.Close()
    ctx:=context.Background()
    for _,sql:=range []string{"INSERT INTO t(v) VALUES('row')","UPDATE t SET v='b' WHERE id=1","DELETE FROM t WHERE id=2"}{
        r,err:=Query(ctx,c,sql,true);if err!=nil||r.Changes!=1{t.Fatalf("approved DML: %v %d",err,r.Changes)}
    }
    for _,sql:=range []string{"DROP TABLE t","ALTER TABLE t ADD c","BEGIN","ATTACH ':memory:' AS b","DELETE FROM t;INSERT INTO t VALUES(5,'oops')","UPDATE t SET v='bad' RETURNING id"}{
        if _,err=Query(ctx,c,sql,true);err==nil{t.Errorf("unexpectedly approved %s",sql)}
    }
    if err=c.Exec("CREATE TRIGGER side_effect AFTER UPDATE ON t BEGIN DELETE FROM t; END;");err!=nil{t.Fatal(err)}
    if _,err=Query(ctx,c,"UPDATE t SET v='oops'",true);err==nil{t.Fatal("trigger allowed")}
    r,err:=Query(ctx,c,"SELECT v FROM t",false)
    if err!=nil||len(r.Rows)!=1||r.Rows[0][0].Value!="b"{t.Fatal("unauthorized change")}
}
