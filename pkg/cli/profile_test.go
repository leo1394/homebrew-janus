package cli

import (
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/deviceprofile"
    "github.com/leo1394/homebrew-janus/internal/store"
)
func TestProfileOfflineAndSelection(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")};p,_,err:=s.Add("tester","invalid.example",22);if err!=nil{t.Fatal(err)}
    if _,err:=execute(t,s,"profile",p.ID);err==nil||!strings.Contains(err.Error(),"no cached profile"){t.Fatal(err)}
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"overview":deviceprofile.Observation("fixture","ok",map[string]string{"cpu":"test"},time.Hour)});err!=nil{t.Fatal(err)}
    out,err:=execute(t,s,"profile",p.ID,"--json");if err!=nil||!strings.Contains(out,`"cpu":"test"`){t.Fatal(out,err)}
    if _,err:=execute(t,s,"profile",p.ID,"--database","app");err==nil{t.Fatal("SSH accepted database selection")}
    if _,err:=execute(t,s,"profile",p.ID,"--table","orders");err==nil{t.Fatal("table without database accepted")}
}
func TestAllDatabaseProfilesOnlyListsVisibleNames(t *testing.T){
    snapshot:=deviceprofile.Snapshot{Sections:map[string]deviceprofile.Section{
        "overview":deviceprofile.Observation("fixture","ok",map[string]any{"databases":map[string]any{"columns":[]string{"Database"},"rows":[][]string{{"app"},{"logs"}}}},time.Hour),
        "database:617070":deviceprofile.Observation("fixture","ok",map[string]string{"table":"orders"},time.Hour),
        "database:68696464656e":deviceprofile.Observation("fixture","ok",map[string]string{"table":"private"},time.Hour),
    }}
    result,err:=allDatabaseProfiles(snapshot);if err!=nil{t.Fatal(err)}
    if len(result.Sections)!=3||result.Sections["database: logs"].Status!="not-collected"||result.Sections["database: app"].Status!="ok"{t.Fatal("visible list or missing metadata incorrect",result)}
}
func TestAllDatabaseFlagValidation(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")};p,_,_:=s.Add("tester","invalid.example",22)
    for _,args:=range [][]string{{"profile",p.ID,"--show-all"},{"profile",p.ID,"--show-all","--database","app"}}{if _,err:=execute(t,s,args...);err==nil{t.Fatal("invalid all-database request accepted")}}
}
func TestMySQLProfileFreshRequiresEveryDirectory(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")};p,_,_:=s.Add("tester","invalid.example",22)
    overview:=deviceprofile.Observation("fixture","ok",map[string]any{"databases":map[string]any{"rows":[][]string{{"app"},{"logs"}}}},time.Hour)
    directory:=deviceprofile.Observation("fixture","ok",map[string]any{"tables":[]string{}},time.Hour)
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"overview":overview,"database:617070":directory});err!=nil{t.Fatal(err)}
    if mysqlProfileFresh(s,p){t.Fatal("missing directory skipped refresh")}
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"database:6c6f6773":directory});err!=nil{t.Fatal(err)}
    if !mysqlProfileFresh(s,p){t.Fatal("complete fresh cache rejected")}
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"database:6c6f6773":deviceprofile.Failure("fixture","failed")});err!=nil{t.Fatal(err)}
    if mysqlProfileFresh(s,p){t.Fatal("failed directory skipped refresh")}
}

func TestMySQLAccessOfflineProfile(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    p,a,_,err:=s.PrepareMySQL("fixture","db.example.test",3306,"","");if err!=nil{t.Fatal(err)}
    p,err=s.RegisterMySQL(p,a);if err!=nil{t.Fatal(err)}
    legacy:=deviceprofile.Observation("fixture","ok",map[string]any{"databases":map[string]any{"rows":[][]string{}}},time.Hour)
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"overview":legacy});err!=nil{t.Fatal(err)}
    out,err:=execute(t,s,"profile",p.ID)
    if err!=nil||!strings.Contains(out,"UNKNOWN")||mysqlProfileFresh(s,p){t.Fatal("old profile needs refresh",out,err)}
    overview:=deviceprofile.Observation("fixture","ok",map[string]any{
        "access":map[string]any{"mode":"read-write","operations":[]string{"SELECT","INSERT"},"limited":true,"serverReadOnly":"on"},
        "databases":map[string]any{"rows":[][]string{{"app"}}},
    },time.Hour)
    dir:=deviceprofile.Observation("fixture","ok",map[string]any{"access":map[string]any{"mode":"read-only","serverReadOnly":"off"}},time.Hour)
    if err:=deviceprofile.Merge(s,p,map[string]deviceprofile.Section{"overview":overview,"database:617070":dir});err!=nil{t.Fatal(err)}
    out,err=execute(t,s,"profile",p.ID,"--show-all")
    if err!=nil||!strings.Contains(out,"READ-WRITE (limited scope) [SELECT, INSERT]")||!strings.Contains(out,"Server read-only: ON")||!strings.Contains(out,"READ-ONLY")||!mysqlProfileFresh(s,p){t.Fatal(out,err)}
    out,err=execute(t,s,"profile",p.ID,"--database","app","--json")
    if err!=nil||!strings.Contains(out,`"mode":"read-only"`)||strings.Contains(out,"read-write"){t.Fatal(out,err)}
}

func TestMySQLProfileSectionAndSchemaLabels(t *testing.T){
    if got:=mysqlSectionLabel("table:617070:6f7264657273");got!="table: app.orders"{t.Fatal(got)}
    summary:=mysqlAccessSummary([]byte(`{"access":{"mode":"read-only","operations":["SELECT"],"schemaOperations":["ALTER"],"serverReadOnly":"super"}}`))
    if summary!="MySQL data access: READ-ONLY [SELECT]\nSchema grants: ALTER\nServer read-only: ON (super_read_only)"{t.Fatal(summary)}
}
