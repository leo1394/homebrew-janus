package sqlresult

import (
    "bytes"
    "encoding/json"
    "strings"
    "testing"

    "github.com/rivo/uniseg"
)

func TestSQLiteGridAlignment(t *testing.T){
    result:=Result{
        Columns:[]string{"id","店名","state"},
        Rows:[][]Cell{
            {{Type:"integer",Value:"7"},{Type:"text",Value:"上海"},{Type:"null"}},
            {{Type:"integer",Value:"123"},{Type:"text",Value:"A"},{Type:"float",Value:"0.5"}},
        },
    }
    var out bytes.Buffer
    want:=strings.Join([]string{
        "+-----+------+-------+",
        "| id  | 店名 | state |",
        "+-----+------+-------+",
        "|   7 | 上海 | NULL  |",
        "| 123 | A    |   0.5 |",
        "+-----+------+-------+",
        "2 rows in set","",
    },"\n")
    if err:=renderSQLite(&out,result,22,false,false);err!=nil{t.Fatal(err)}
    if out.String()!=want{t.Fatalf("unexpected alignment:\n%s",out.String())}
    out.Reset()
    if err:=renderSQLite(&out,result,21,false,false);err!=nil{t.Fatal(err)}
    for _,part:=range []string{"1. row","2. row","   id: 7"," 店名: 上海","state: NULL","2 rows in set"}{
        if !strings.Contains(out.String(),part){t.Errorf("missing %q in %s",part,out.String())}
    }
}

func TestSQLiteWideValuesStayWithinTerminal(t *testing.T){
    value:=strings.Repeat("上海🚀e\u0301",12)
    result:=Result{
        Columns:[]string{"planId","extraInfo","extraInfo","very_long_column_name_with_a_suffix"},
        Rows:[][]Cell{{
            {Type:"text",Value:"P123"},{Type:"text",Value:value},
            {Type:"text",Value:"x\ny\tz"},{Type:"blob",Value:"aabb",Size:2},
        }},Truncated:true,
    }
    var out bytes.Buffer
    if err:=renderSQLite(&out,result,32,false,false);err!=nil{t.Fatal(err)}
    text:=out.String()
    for _,line:=range strings.Split(text,"\n"){
        if uniseg.StringWidth(line)>32&&!strings.HasPrefix(line,"Result truncated"){t.Errorf("line overflow: %q",line)}
        if strings.HasPrefix(strings.TrimSpace(line),"\u0301"){t.Error("split combining character")}
    }
    for _,part:=range []string{"planId: P123","x\\ny\\tz","BLOB(2) aabb","1 row in set","Result truncated"}{
        if !strings.Contains(text,part){t.Errorf("missing %q in %s",part,text)}
    }
    if strings.Count(text,"extraInfo:")!=2||strings.Count(text,"🚀")!=12{t.Fatal("lost a column or value")}
}

func TestSQLiteOutputModes(t *testing.T){
    r:=Result{Columns:[]string{"id"},Rows:[][]Cell{{{Type:"integer",Value:"9223372036854775807"}}}}
    var out bytes.Buffer
    if err:=Print(&out,r,"vertical");err!=nil{t.Fatal(err)}
    if !strings.Contains(out.String(),"id: 9223372036854775807"){t.Fatal(out.String())}
    out.Reset()
    if err:=Print(&out,r,"json");err!=nil{t.Fatal(err)}
    want,_:=json.Marshal(r)
    if out.String()!=string(want)+"\n"{t.Fatal("JSON output changed")}
    out.Reset()
    if err:=Print(&out,Result{Columns:r.Columns},"table");err!=nil{t.Fatal(err)}
    if out.String()!="Empty set\n"{t.Fatal(out.String())}
    out.Reset()
    if err:=Print(&out,Result{Changes:1},"table");err!=nil{t.Fatal(err)}
    if out.String()!="Query OK, 1 row affected\n"{t.Fatal(out.String())}
}

func TestSQLiteMetadataWrapsOneLongValue(t *testing.T){
    result:=Result{Columns:[]string{"Name","Default"},Rows:[][]Cell{
        Fields("state","1"),Fields("memo",strings.Repeat("上海",10)),
        Fields("city",strings.Repeat("北京",10)),Fields("code","2"),
    }}
    var out bytes.Buffer
    if err:=renderSQLite(&out,result,32,false,true);err!=nil{t.Fatal(err)}
    text:=out.String()
    if strings.Count(text,"上海")!=10||strings.Count(text,"北京")!=10||strings.Count(text,"| city")!=1||
        !strings.Contains(text,"4 rows in set")||strings.Contains(text,"+\n+"){t.Fatal(text)}
    for _,line:=range strings.Split(text,"\n"){
        if strings.HasPrefix(line,"|")&&uniseg.StringWidth(line)!=32{t.Errorf("misaligned %q",line)}
    }
}
