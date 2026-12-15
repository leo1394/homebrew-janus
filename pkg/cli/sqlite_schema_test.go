package cli

import (
    "bytes"
    "encoding/json"
    "strings"
    "testing"

    "github.com/rivo/uniseg"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

func TestSQLiteSchemaLayout(t *testing.T){
    ddl:="CREATE TABLE plan (\r\n              planId TEXT PRIMARY KEY,\n"+
        "              state    INTEGER DEFAULT 1,\n              [cost,net] DECIMAL(10,2),"+
        " extraInfo TEXT DEFAULT 'a,''b,  c)', CHECK (state IN (1,2)), UNIQUE (state,[cost,net])) WITHOUT ROWID"
    r:=engine.Result{Columns:[]string{"sql"},Rows:[][]engine.Cell{
        sqliteFields(ddl),sqliteFields("CREATE INDEX ix ON plan(state, planId)"),
    }}
    var out bytes.Buffer
    if err:=printSQLiteCommand(&out,r,"table",".schema");err!=nil{t.Fatal(err)}
    want:="CREATE TABLE plan (\n"+
        "  planId     TEXT PRIMARY KEY,\n"+
        "  state      INTEGER DEFAULT 1,\n"+
        "  [cost,net] DECIMAL(10, 2),\n"+
        "  extraInfo  TEXT DEFAULT 'a,''b,  c)',\n"+
        "  CHECK (state IN (1, 2)),\n"+
        "  UNIQUE (state, [cost,net])\n"+
        ") WITHOUT ROWID;\n\n"+
        "CREATE INDEX ix ON plan(state, planId);\n2 rows in set\n"
    if out.String()!=want{t.Fatalf("unexpected schema:\n%s",out.String())}
    out.Reset()
    if err:=printSQLiteCommand(&out,r,"json",".schema");err!=nil{t.Fatal(err)}
    raw,_:=json.Marshal(r)
    if out.String()!=string(raw)+"\n"{t.Fatal("JSON schema was reformatted")}
    out.Reset()
    if err:=printSQLiteCommand(&out,r,"table","");err!=nil{t.Fatal(err)}
    if !strings.Contains(out.String(),"sql: CREATE TABLE plan (\\r\\n"){t.Fatal("arbitrary SQL text reformatted")}
}

func TestSQLiteSchemaQuotesAndComments(t *testing.T){
    sql:="CREATE TABLE \"订单\"(\"a\"\"b,c\" TEXT, -- note, )\n [字段] TEXT DEFAULT '中文,()' /* , */,"+
        " `c,d` INT, PRIMARY KEY (\"a\"\"b,c\", [字段])) STRICT;"
    got:=strings.Join(sqliteDDL(sql,80),"\n")
    for _,part:=range []string{"\"a\"\"b,c\"","-- note, )\n","'中文,()' /* , */","PRIMARY KEY (\"a\"\"b,c\", [字段])",") STRICT;"}{
        if !strings.Contains(got,part){t.Errorf("lost %q in %s",part,got)}
    }
    trigger:="CREATE TRIGGER tr AFTER UPDATE ON plan BEGIN UPDATE plan SET state=1 WHERE state=2; SELECT 'x;y'; END"
    view:="CREATE VIEW v AS SELECT id,name FROM plan WHERE id > 0"
    r:=engine.Result{Columns:[]string{"sql"},Rows:[][]engine.Cell{sqliteFields(trigger),sqliteFields(view)}}
    var out bytes.Buffer
    if err:=sqliteSchema(&out,r,80,true);err!=nil{t.Fatal(err)}
    for _,part:=range []string{"1. row","BEGIN\n  UPDATE plan SET state=1 WHERE state=2;\n  SELECT 'x;y';\nEND;","2. row","CREATE VIEW v AS\n  SELECT id, name\n  FROM plan\n  WHERE id > 0;"}{
        if !strings.Contains(out.String(),part){t.Errorf("missing %q in %s",part,out.String())}
    }
}

func TestSQLiteNarrowSchema(t *testing.T){
    ddl:="CREATE TABLE plan("+strings.Repeat("     field TEXT DEFAULT '上海，字段很长' ,\n",40)+"last TEXT DEFAULT 'x\x1b[31m')"
    r:=engine.Result{Columns:[]string{"sql"},Rows:[][]engine.Cell{sqliteFields(ddl)},Truncated:true}
    var out bytes.Buffer
    if err:=sqliteSchema(&out,r,24,false);err!=nil{t.Fatal(err)}
    if strings.Count(out.String(),"field")!=40||strings.ContainsAny(out.String(),"\x1b\r")||!strings.Contains(out.String(),"Result truncated"){t.Fatal("invalid schema output")}
    for _,line:=range strings.Split(strings.TrimSpace(out.String()),"\n"){
        if strings.TrimSpace(line)==""||uniseg.StringWidth(line)>24&&!strings.HasPrefix(line,"Result truncated"){t.Fatalf("bad line %q",line)}
    }
}

func TestSQLiteMetadataLabels(t *testing.T){
    for _,tc:=range []struct{command string;columns,fields,want []string}{
        {".columns",[]string{"cid","name","type","notnull","dflt_value","pk"},[]string{"0","planId","TEXT","1","''","2"},[]string{"Not null","Default","YES","2"}},
        {".indexes",[]string{"seq","name","unique","origin","partial"},[]string{"0","idx","1","pk","0"},[]string{"Origin","PRIMARY KEY","YES","NO"}},
    }{
        r:=engine.Result{Columns:tc.columns,Rows:[][]engine.Cell{sqliteFields(tc.fields...)}}
        raw,_:=json.Marshal(r)
        var out bytes.Buffer
        if err:=printSQLiteCommand(&out,r,"table",tc.command);err!=nil{t.Fatal(err)}
        for _,want:=range tc.want{if !strings.Contains(out.String(),want){t.Fatalf("missing %q: %s",want,out.String())}}
        out.Reset()
        if err:=printSQLiteCommand(&out,r,"json",tc.command);err!=nil{t.Fatal(err)}
        if out.String()!=string(raw)+"\n"{t.Error("raw PRAGMA changed")}
    }
}
