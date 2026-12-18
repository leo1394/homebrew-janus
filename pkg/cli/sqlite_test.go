package cli

import (
    "github.com/leo1394/homebrew-janus/internal/mobilecli"
    "github.com/leo1394/homebrew-janus/internal/sqlresult"
    "bufio"
    "bytes"
    "context"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/mobile"
    sqlite "github.com/leo1394/homebrew-janus/internal/mobilesqlite"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestSQLiteShellHelp(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    session:=&sqlite.Session{Target:sqlite.Target{App:"dev.example.app",Database:"inventory",Name:"inventory.db",Identity:"generation",Provider:"android"}}
    if err:=sqlite.Save(st,&session.Target);err!=nil{t.Fatal(err)}
    var out bytes.Buffer
    cmd:=&cobra.Command{};cmd.SetContext(context.Background());cmd.SetOut(&out)
    session.Entries=[]sqlite.Entry{{Candidate:engine.Candidate{ID:"inventory",Name:"inventory.db",Digest:"snapshot"}}}
    input:=bufio.NewReader(strings.NewReader(".unknown\n.help\n.info\n.databases\n.quit\n"))
    if err:=mobilecli.SQLiteShell(cmd,st,session,input,false);err!=nil{t.Fatal(err)}
    for _,text:=range []string{"Unknown command. Type .help",".tables",".schema [TABLE]",".columns TABLE",".indexes TABLE",".databases",".info",".mode table|json|vertical","\\G",".refresh",".write",".readonly",".quit","without a semicolon"}{
        if !strings.Contains(out.String(),text){t.Errorf("missing %q",text)}
    }
    if strings.Count(out.String(),"| Application")!=2||!strings.Contains(out.String(),"| inventory | inventory.db | snapshot | *"){
        t.Fatal("missing session or database information after .help",out.String())
    }
}

func TestSQLiteDatabaseAutoSelection(t *testing.T){
    enabled:=selector.Candidate{Name:"inventory.db"}
    disabled:=selector.Candidate{Name:"archive.db",Disabled:true}
    cmd:=&cobra.Command{};cmd.SetIn(strings.NewReader(""))
    for _,tty:=range []bool{false,true}{
        for _,tc:=range []struct{choices []selector.Candidate;want int}{
            {[]selector.Candidate{enabled},0},
            {[]selector.Candidate{disabled,enabled,disabled},1},
        }{
            index,err:=mobilecli.SQLiteDatabaseIndex(cmd,tc.choices,"auto",tty)
            if err!=nil||index!=tc.want{t.Fatalf("tty=%v: index %d, error %v",tty,index,err)}
        }
        if _,err:=mobilecli.SQLiteDatabaseIndex(cmd,[]selector.Candidate{disabled},"live",tty);err==nil||!strings.HasPrefix(err.Error(),"LIVE_UNAVAILABLE"){t.Fatal("unavailable database was selectable")}
        if _,err:=mobilecli.SQLiteDatabaseIndex(cmd,[]selector.Candidate{enabled,disabled,enabled},"auto",tty);err==nil{t.Fatal("multiple available databases must require selection")}
    }
}

func TestSQLiteStatementBoundary(t *testing.T){
    for _,tc:=range []struct{sql string;complete bool}{
        {"SELECT ';' -- ;",false},{"SELECT 'a'';b';--tail",true},{"SELECT [a;b]",false},
        {"SELECT 1 /* ; */",false},{"SELECT 1; /* end */",true},{"SELECT '\\';",true},
    }{
        if sqlresult.StatementComplete(tc.sql,true)!=tc.complete{t.Errorf("wrong boundary %q",tc.sql)}
    }
    if !sqlComplete("SELECT 1; # trailing comment")||sqlComplete("SELECT '\\';"){t.Fatal("MySQL quoting changed")}
}

func TestSQLiteOfflineProfile(t *testing.T){
    root:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    row:=sqlite.Target{App:"dev.example.app",Database:"orders",Name:"orders.db",Mobile:"device",Device:"test",Identity:"generation",Tables:[]sqlite.Table{{Name:"orders",Columns:[]string{"id"}}}}
    if err:=sqlite.Save(root,&row);err!=nil{t.Fatal(err)}
    saved,err:=savedDevices(root)
    if err!=nil||len(saved)!=1||!saved[0].IsSQLite(){t.Fatal("missing saved SQLite device",err)}
    var out bytes.Buffer
    cmd:=&cobra.Command{Use:"profile"};cmd.SetContext(context.Background());cmd.SetOut(&out)
    if err=mobilecli.SQLiteProfile(cmd,root,mobile.New(root.Root),saved[0],nil,false,true);err!=nil||!strings.Contains(out.String(),`"columns":["id"]`){t.Fatalf("offline read: %v",err)}
    if err=sqlite.Revoke(root,row.ID,true);err!=nil{t.Fatal(err)}
    saved,err=savedDevices(root);if err!=nil||len(saved)!=0{t.Fatal("removed profile still visible")}
}

func TestSQLiteOutputFiltersTerminalControls(t *testing.T){
    var out bytes.Buffer
    result:=engine.Result{Columns:[]string{"x\x1b"},Rows:[][]engine.Cell{{{Type:"text",Value:"\x1b[31m\r\u202etest"}}}}
    if err:=sqlresult.Print(&out,result,"table");err!=nil{t.Fatal(err)}
    if strings.ContainsAny(out.String(),"\x1b\r\u202e"){t.Fatal("unsafe control character displayed")}
}

func TestSQLiteRenameByDeviceIDAndName(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    target:=sqlite.Target{Platform:"android",App:"dev.example.app",Database:"orders",Name:"orders.db",Mobile:"phone",Device:"Demo",Identity:"generation",Epoch:4}
    if err:=sqlite.Save(st,&target);err!=nil{t.Fatal(err)}
    stale:=target
    id:=displayID(target.ID)
    if _,err:=executeMobile(t,st,"rename",id,"Orders","·","Demo");err!=nil{t.Fatal(err)}
    if err:=sqlite.Save(st,&stale);err!=nil{t.Fatal(err)}
    for _,args:=range [][]string{{"profile",id},{"__complete","connect","Ord"}}{
        out,err:=executeMobile(t,st,args...)
        if err!=nil||!strings.Contains(out,"Orders · Demo"){t.Fatalf("%v: %s %v",args,out,err)}
    }
    if _,err:=executeMobile(t,st,"rename","orders · demo","Orders  Archive");err!=nil{t.Fatal(err)}
    fresh:=target;fresh.ID="";fresh.Epoch=0
    if err:=sqlite.Save(st,&fresh);err!=nil{t.Fatal(err)}
    got,err:=sqlite.Get(st,target.ID)
    if err!=nil||got.DisplayName!="Orders  Archive"||got.Name!="orders.db"||got.Database!="orders"||got.Identity!=target.Identity||got.Epoch!=4{
        t.Fatalf("rename or reopen changed target: %+v %v",got,err)
    }
    out,err:=executeMobile(t,st,"profile","Orders  Archive","--json")
    if err!=nil||!strings.Contains(out,`"displayName":"Orders  Archive"`)||!strings.Contains(out,`"name":"orders.db"`){t.Fatal("profile lookup failed",err)}
}

func TestSQLiteListingRequiresMobile(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    target:=sqlite.Target{App:"dev.example.app",Database:"orders",Name:"orders.db",Mobile:"phone",Device:"Demo",Identity:"generation"}
    if err:=sqlite.Save(st,&target);err!=nil{t.Fatal(err)}
    if _,err:=executeMobile(t,st,"rename",target.ID,"Orders · Demo");err!=nil{t.Fatal(err)}
    m:=mobile.New(st.Root)
    m.Lookup=func(string)(string,error){return "",os.ErrNotExist}
    m.Run=func(context.Context,string,...string)([]byte,error){return nil,os.ErrNotExist}
    for _,enabled:=range []bool{false,true}{
        for _,flag:=range []string{"","--list","--json"}{
            cmd,err:=New(Options{Store:st,Mobile:mobilecli.New(m)});if err!=nil{t.Fatal(err)}
            args:=[]string{"devices"}
            if flag!=""{args=append(args,flag)}
            if enabled{args=append(args,"--mobile")}
            var out bytes.Buffer
            cmd.SetOut(&out);cmd.SetErr(&bytes.Buffer{});cmd.SetArgs(args)
            if err=cmd.Execute();err!=nil{t.Fatal(args,err)}
            for _,v:=range []string{displayID(target.ID),"Orders · Demo","sqlite"}{
                if strings.Contains(out.String(),v)!=enabled{t.Fatalf("%v unexpected listing: %s",args,out.String())}
            }
        }
    }
}

func TestSQLiteStatusFollowsMobileID(t *testing.T){
    phones:=[]mobile.Device{
        {Platform:"android",ID:"one",Name:"Demo",Transports:[]mobile.Transport{{Medium:"usb",State:"offline"},{Medium:"wireless",State:"available"}}},
        {Platform:"ios",ID:"one",Name:"Demo",Transports:[]mobile.Transport{{State:"offline"}}},
        {Platform:"android",ID:"two",Name:"Demo",Transports:[]mobile.Transport{{State:"unauthorized"}}},
    }
    targets:=[]sqlite.Target{
        {ID:"database:a",Mobile:phones[1].DisplayID(),DisplayName:"Renamed"},
        {ID:"database:b",Mobile:phones[0].DisplayID()},
        {ID:"database:c",Mobile:phones[2].DisplayID()},
        {ID:"database:d",Mobile:phones[0].DisplayID()},
        {ID:"database:e",Mobile:"missing",Device:"Demo"},
    }
    rows:=mobilecli.MobileSummaries(phones,targets)
    if len(rows)!=len(phones)+len(targets){t.Fatal("missing device")}
    for i,index:=range []int{1,0,2,0}{
        db,phone:=rows[len(phones)+i],rows[index]
        if db.Type!="sqlite"||db.ID!=displayID(targets[i].ID)||db.Name!=targets[i].Profile().Name||
            db.Connected==nil||db.Ready==nil||*db.Connected!=*phone.Connected||*db.Ready!=*phone.Ready{
            t.Fatalf("status mismatch for %s and %s",db.ID,phone.ID)
        }
    }
    if missing:=rows[len(rows)-1];missing.Connected!=nil||missing.Ready!=nil{t.Fatal("unknown phone inherited another device's status")}
}

func TestSQLiteRenameRejectsInvalidAndDuplicateNames(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    other,_,err:=st.Add("demo","example.com",22);if err!=nil{t.Fatal(err)}
    a:=sqlite.Target{App:"dev.example.app",Database:"a",Name:"a.db",Mobile:"phone",Device:"Demo",Identity:"g1"}
    b:=a;b.Database="b";b.Name="b.db"
    if err=sqlite.Save(st,&a);err!=nil{t.Fatal(err)}
    if err=sqlite.Save(st,&b);err!=nil{t.Fatal(err)}
    if _,err=executeMobile(t,st,"rename",a.ID,"Orders");err!=nil{t.Fatal(err)}
    for _,pair:=range [][2]string{
        {other.ID,"oRDERS"},{other.ID,b.Profile().Name},{b.ID,"orders"},{a.ID,strings.ToUpper(other.Name)},
        {a.ID," "},{a.ID,"tab\tname"},{a.ID,"bad\x1b[31m"},{a.ID,"bad\u202e"},{a.ID,strings.Repeat("x",801)},
    }{
        if _,err=executeMobile(t,st,"rename",pair[0],pair[1]);err==nil{t.Fatal("accepted invalid or duplicate name")}
    }
    for id,name:=range map[string]string{other.ID:other.Name,a.ID:"Orders",b.ID:b.Profile().Name}{
        rows,err:=savedDevices(st);if err!=nil{t.Fatal(err)}
        p,err:=resolve(rows,id);if err!=nil||p.Name!=name{t.Fatalf("unexpected mutation for %s: %q %v",id,p.Name,err)}
    }
    if _,err=executeMobile(t,st,"rename",other.ID,"Build Server");err!=nil{t.Fatal(err)}
}

func TestSQLiteVerticalTerminator(t *testing.T){
    for _,tc:=range []struct{input,want string;vertical bool}{
        {"SELECT *\nFROM plan LIMIT 5\\G\n","SELECT *\nFROM plan LIMIT 5;",true},
        {"SELECT '\\G';","SELECT '\\G';",false},
        {"SELECT '\\G","",false},
        {"SELECT 1 -- \\G\n","",false},
        {"SELECT 1 /* \\G","",false},
        {"SELECT 1; -- \\G","SELECT 1; -- \\G",false},
    }{
        sql,vertical:=mobilecli.SQLiteStatement(tc.input)
        if sql!=tc.want||vertical!=tc.vertical{t.Errorf("%q produced %q, vertical=%v",tc.input,sql,vertical)}
    }
}
