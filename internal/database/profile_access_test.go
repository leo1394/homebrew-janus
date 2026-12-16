package database

import (
    "context"
    "database/sql"
    "encoding/json"
    "errors"
    "strings"
    "testing"
)

func grantResults(lines ...string)Result{
    r:=Result{}
    for i:=range lines{r.Rows=append(r.Rows,[]*string{&lines[i]})}
    return r
}

func TestProfileGrantsScope(t *testing.T){
    read:="GRANT SELECT, SHOW VIEW ON *.* TO fixture"
    update:="GRANT UPDATE (\x60title\x60, \x60name\x60) ON \x60app\x60.\x60items\x60 TO fixture"
    all:="GRANT ALL PRIVILEGES ON *.* TO fixture WITH GRANT OPTION"
    revoke:="REVOKE INSERT, UPDATE, DELETE ON \x60app\x60.* FROM fixture"
    write:="GRANT SELECT, INSERT, UPDATE, DELETE ON *.* TO fixture"
    for _,tt:=range []struct{grants []string;db,table,mode,ops string;limited bool}{
        {[]string{read},"","","read-only","SELECT",false},
        {[]string{all},"","","read-write","SELECT,INSERT,UPDATE,DELETE",false},
        {[]string{"GRANT SELECT, ALTER ON app.* TO fixture"},"app","","read-only","SELECT",false},
        {[]string{read,update},"","","read-write","SELECT,UPDATE",true},
        {[]string{read,update},"app","","read-write","SELECT,UPDATE",true},
        {[]string{read,update},"app","items","read-write","SELECT,UPDATE",true},
        {[]string{read,update},"app","other","read-only","SELECT",false},
        {[]string{read,update},"logs","","read-only","SELECT",false},
        {[]string{write,revoke},"app","items","read-only","SELECT",false},
        {[]string{write,revoke},"","","read-write","SELECT,INSERT,UPDATE,DELETE",true},
        {[]string{"GRANT INSERT ON app.* TO fixture"},"app","","write-only","INSERT",false},
        {[]string{"GRANT USAGE ON *.* TO fixture"},"","","none","",false},
        {[]string{"GRANT SELECT ON \x60app\\_test\x60.* TO fixture"},"app_test","","read-only","SELECT",false},
        {[]string{read,"GRANT UPDATE ON \x60app%\x60.* TO fixture"},"app_test","","unknown","",false},
        {[]string{read,"unexpected output"},"","","unknown","",false},
        {nil,"","","unknown","",false},
    }{
        got:=summarizeGrants(Access{Mode:"unknown"},grantResults(tt.grants...),tt.db,tt.table,nil)
        if tt.db=="app"&&len(tt.grants)==1&&strings.Contains(tt.grants[0],"ALTER")&&strings.Join(got.SchemaOperations,",")!="ALTER"{t.Fatal("schema privilege hidden")}
        if got.Mode!=tt.mode||strings.Join(got.Operations,",")!=tt.ops||got.Limited!=tt.limited{t.Errorf("%+v: got %+v",tt,got)}
    }
}

func TestProfileActiveRolesAndServerState(t *testing.T){
    for _,tt:=range []struct{role,mode string}{
        {"NONE","read-only"},{"\x60writer\x60@\x60%\x60","read-write"},{"untrusted; statement","unknown"},
    }{
        access:=observeAccess(func(q string)(Result,error){
            switch q{
            case accessSettings:
                key,val:="super_read_only","ON";return Result{Rows:[][]*string{{&key,&val}}},nil
            case "SHOW GRANTS":return grantResults("GRANT SELECT ON *.* TO fixture","GRANT \x60writer\x60@\x60%\x60 TO fixture"),nil
            case "SELECT CURRENT_ROLE()":return grantResults(tt.role),nil
            case "SHOW GRANTS FOR CURRENT_USER USING 'writer'@'%'":return grantResults("GRANT SELECT, INSERT ON *.* TO fixture"),nil
            default:t.Fatal("unexpected query",q);return Result{},nil
            }
        },"","")
        if access.Mode!=tt.mode||access.ServerReadOnly!="super"{t.Fatal(access)}
    }
    denied:=observeAccess(func(string)(Result,error){return Result{},errors.New("denied")},"","")
    if denied.Mode!="unknown"||denied.ServerReadOnly!="unknown"{t.Fatal(denied)}
}

func TestProfileCachesOnlyGrantSummary(t *testing.T){
    f:=&readFixture{grants:[]string{"GRANT SELECT ON *.* TO secret_principal IDENTIFIED BY PASSWORD 'private-hash'"}}
    db:=sql.OpenDB(readConnector{f});defer db.Close()
    s:=NewSessions(db,"fixture");defer s.Shutdown()
    section,err:=s.CollectProfile(context.Background(),"","");if err!=nil{t.Fatal(err)}
    var result struct{Access Access}
    if json.Unmarshal(section.Data,&result)!=nil||result.Access.Mode!="read-only"{t.Fatal("missing read-only summary")}
    for _,raw:=range []string{"GRANT ","secret_principal","private-hash"}{if strings.Contains(string(section.Data),raw){t.Fatal("grant text escaped")}}
    for _,q:=range f.queries{if !strings.HasPrefix(q,"SELECT ")&&!strings.HasPrefix(q,"SHOW "){t.Fatal("unexpected statement")}}
}
