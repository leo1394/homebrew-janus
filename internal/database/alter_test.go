package database

import "testing"

func TestAlterScopeGrammar(t *testing.T){
    for _,q:=range []string{"ALTER TABLE tasks ADD COLUMN note VARCHAR(100) NULL","ALTER TABLE tasks MODIFY COLUMN priority BIGINT NOT NULL","ALTER TABLE tasks DROP COLUMN obsolete","ALTER TABLE tasks RENAME COLUMN old_name TO new_name","ALTER TABLE tasks ADD UNIQUE INDEX task_idx (id, status)","ALTER TABLE tasks DROP INDEX task_idx"}{if table,err:=ValidateAlterQuery(q,nil);err!=nil||table!="tasks"{t.Fatal(q,err)}}
    for _,q:=range []string{"ALTER TABLE other.tasks DROP COLUMN data","ALTER TABLE tasks RENAME TO other.tasks","ALTER TABLE tasks ENGINE = MyISAM","ALTER TABLE tasks ADD COLUMN x","ALTER TABLE tasks ADD COLUMN x INT, DROP COLUMN y","ALTER TABLE tasks DROP COLUMN x; DELETE FROM tasks","ALTER TABLE tasks ADD COLUMN x INT GENERATED ALWAYS AS (custom_udf())","ALTER TABLE tasks ADD FOREIGN KEY (id) REFERENCES other.tasks(id)","ALTER TABLE tasks ADD COLUMN x INT DEFAULT 1","ALTER TABLE tasks ADD COLUMN x VARCHAR(","ALTER TABLE tasks ADD UNIQUE x INT"}{if _,err:=ValidateAlterQuery(q,nil);err==nil{t.Fatal("unsafe ALTER accepted",q)}}
    if _,err:=ValidateAlterQuery("ALTER TABLE tasks DROP COLUMN data",[]any{nil});err==nil{t.Fatal("unexpected params admitted")}
}
