package cli

import (
    "github.com/leo1394/homebrew-janus/internal/sqlresult"
    "bufio"
    "context"
    "errors"
    "fmt"
    "io"
    "os"
    "regexp"
    "strconv"
    "strings"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

var pgDollar=regexp.MustCompile("^(\\$[a-zA-Z_][a-zA-Z_0-9]*\\$|\\$\\$)")
func postgresComplete(s string)bool{
    complete:=false
    for i:=0;i<len(s);{
        switch{
        case strings.HasPrefix(s[i:],"--"):
            end:=strings.IndexByte(s[i:],'\n');if end<0{return complete};i+=end+1
        case strings.HasPrefix(s[i:],"/*"):
            depth:=1;i+=2
            for i<len(s)&&depth>0{
                switch{case strings.HasPrefix(s[i:],"/*"):depth++;i+=2
                case strings.HasPrefix(s[i:],"*/"):depth--;i+=2
                default:i++}
            }
            if depth!=0{return false}
        case strings.ContainsRune(" \r\n\t",rune(s[i])):i++
        case s[i]=='\''||s[i]=='"':
            complete=false;q:=s[i];escape:=q=='\''&&i>0&&(s[i-1]=='E'||s[i-1]=='e');i++
            for i<len(s){
                if escape&&s[i]=='\\'{i+=2;continue}
                i++;if s[i-1]==q{if i<len(s)&&s[i]==q{i++;continue};break}
            }
        case s[i]=='$':
            complete=false;tag:=pgDollar.FindString(s[i:]);if tag==""{i++;continue}
            i+=len(tag);end:=strings.Index(s[i:],tag);if end<0{return false};i+=end+len(tag)
        default:complete=s[i]==';';i++
        }
    }
    return complete
}

var pgMeta=map[string]string{
    "\\l":"SELECT datname AS database, pg_catalog.pg_get_userbyid(datdba) AS owner FROM pg_catalog.pg_database ORDER BY 1",
    "\\dn":"SELECT schema_name, schema_owner FROM information_schema.schemata ORDER BY 1",
    "\\dt":"SELECT table_schema, table_name FROM information_schema.tables WHERE table_type='BASE TABLE' AND table_schema NOT IN ('pg_catalog','information_schema') ORDER BY 1,2",
    "\\dv":"SELECT table_schema, table_name FROM information_schema.views WHERE table_schema NOT IN ('pg_catalog','information_schema') ORDER BY 1,2",
    "\\du":"SELECT rolname, rolsuper, rolcreatedb, rolcanlogin FROM pg_catalog.pg_roles ORDER BY 1",
}
func postgresMeta(line string)(string,error){
    if q,ok:=pgMeta[line];ok{return q,nil}
    parts:=strings.Fields(line)
    if len(parts)==2&&parts[0]=="\\d"{
        names:=strings.Split(parts[1],".")
        if len(names)==1{names=append([]string{"public"},names...)}
        if len(names)==2&&database.PostgresIdentifier(names[0])&&database.PostgresIdentifier(names[1]){
            return "SELECT column_name, data_type, is_nullable, column_default FROM information_schema.columns WHERE table_schema='"+names[0]+"' AND table_name='"+names[1]+"' ORDER BY ordinal_position",nil
        }
    }
    return "",errors.New("invalid PostgreSQL command; use \\? for help")
}

func printPostgres(out io.Writer,r database.Result,mode string)error{
    if len(r.Columns)==0{_,err:=fmt.Fprintln(out,sqlresult.Text(r.Command));return err}
    result:=sqlresult.Result{Columns:r.Columns}
    for _,row:=range r.Rows{
        values:=make([]sqlresult.Cell,len(row))
        for i,v:=range row{if v==nil{values[i].Type="null"}else{values[i]=sqlresult.Cell{Type:"text",Value:*v}}}
        result.Rows=append(result.Rows,values)
    }
    if err:=sqlresult.Print(out,result,mode);err!=nil{return err}
    if r.Truncated{_,err:=fmt.Fprintln(out,"Results truncated at 1000 rows or 1 MiB.");return err}
    return nil
}

func postgresPicker(cmd *cobra.Command)database.PostgresPicker{
    return func(ctx context.Context,names []string)(int,error){
        switch len(names){
        case 0:return -1,errors.New("no PostgreSQL databases allow CONNECT for this login")
        case 1:return 0,nil
        }
        in,ok:=cmd.InOrStdin().(*os.File)
        if !ok||!term.IsTerminal(int(in.Fd())){return -1,errors.New("multiple PostgreSQL databases available; specify -d NAME or --database NAME")}
        choices:=make([]selector.Candidate,len(names))
        for i,name:=range names{choices[i]=selector.Candidate{Name:name,Path:strconv.Itoa(i)}}
        item,ok,err:=selector.SelectOne(ctx,in,cmd.ErrOrStderr(),selector.Prompt{Title:"Select database",Searchable:true},choices)
        if err!=nil{return -1,err};if !ok{return -1,errors.New("database selection cancelled")}
        return strconv.Atoi(item.Path)
    }
}

func refreshPGList(cmd *cobra.Command,r database.Runtime,p janus.Profile,path string){
    if _,err:=r.RefreshPostgresCatalog(cmd.Context(),p,path);err!=nil{
        fmt.Fprintln(cmd.ErrOrStderr(),"Warning: PostgreSQL database list was not refreshed. Retry with janus profile DEVICE_ID --refresh.")
    }
}

func connectPostgres(cmd *cobra.Command,r database.Runtime,p janus.Profile)error{
    var path string;var err error
    if p.Database==""{
        path,err=r.SelectPostgres(cmd.Context(),&p,postgresPicker(cmd))
    }else{
        a,e:=r.Store.Account(p.AccountID);if e!=nil{return e}
        path,err=r.Ensure(cmd.Context(),&p,a,false,false)
        if err==nil{refreshPGList(cmd,r,p,path)}
    }
    if err!=nil{return reportMySQLStartup(cmd,err)}
    return postgresREPL(cmd,r,p,path)
}

func openPGClient(ctx context.Context,path string,p janus.Profile)(*database.Client,string,error){
    c,err:=database.Dial(ctx,path);if err!=nil{return nil,"",err}
    reply,err:=c.Call(ctx,database.Request{Method:"open"})
    if err!=nil{c.Close();return nil,"",err}
    if reply.Session==nil||reply.DeviceID!=p.ID||reply.Binding!=database.Binding(p){c.Close();return nil,"",errors.New("PostgreSQL session binding mismatch")}
    return c,reply.Session.ID,nil
}
func switchPGClient(cmd *cobra.Command,r database.Runtime,p janus.Profile,name string,c *database.Client,id string)(*database.Client,string,janus.Profile,error){
    ctx:=cmd.Context()
    if _,err:=c.Call(ctx,database.Request{Method:"can-switch",SessionID:id});err!=nil{return nil,"",p,err}
    if name==""{return nil,"",p,errors.New("expected a database name")}
    next:=p;next.Database=name
    a,err:=r.Store.Account(next.AccountID);if err!=nil{return nil,"",p,err}
    path,err:=r.Ensure(ctx,&next,a,false,false);if err!=nil{return nil,"",p,err}
    client,sid,err:=openPGClient(ctx,path,next)
    if err==nil{refreshPGList(cmd,r,next,path)}
    return client,sid,next,err
}

func postgresREPL(cmd *cobra.Command,r database.Runtime,p janus.Profile,path string)error{
    ctx:=cmd.Context();c,id,err:=openPGClient(ctx,path,p);if err!=nil{return err};defer func(){c.Close()}()
    out,info:=cmd.OutOrStdout(),cmd.ErrOrStderr()
    fmt.Fprintln(info,"PostgreSQL session. End one statement with ';'. Use \\? for help or \\q to quit.")
    input:=bufio.NewScanner(cmd.InOrStdin());input.Buffer(make([]byte,4096),256<<10)
    f,ok:=cmd.InOrStdin().(*os.File);interactive:=ok&&term.IsTerminal(int(f.Fd()))
    mode:="table";var statement strings.Builder
    for{
        if interactive{prompt:="postgresql["+sqlresult.Text(p.Database)+"]> ";if statement.Len()>0{prompt="    -> "};fmt.Fprint(info,prompt)}
        if !input.Scan(){break}
        line:=strings.TrimSpace(input.Text());var query string
        if statement.Len()==0&&line==""{continue}
        if statement.Len()==0&&strings.HasPrefix(line,"\\"){
            switch{
            case line=="\\q":return nil
            case line=="\\?":fmt.Fprintln(info,"\\l databases   \\c NAME switch database on this device   \\dn schemas   \\dt tables   \\dv views\n\\d [schema.]table columns   \\du roles   \\x toggle vertical output   \\q exit");continue
            case line=="\\x":if mode=="table"{mode="vertical"}else{mode="table"};fmt.Fprintln(info,"Output:",mode);continue
            case strings.HasPrefix(line,"\\c "):
                next,sid,profile,err:=switchPGClient(cmd,r,p,strings.TrimSpace(line[3:]),c,id)
                if err!=nil{fmt.Fprintln(info,err);continue}
                c.Close();c,id,p=next,sid,profile;fmt.Fprintln(info,"Connected to",sqlresult.Text(p.Database));continue
            default:query,err=postgresMeta(line);if err!=nil{fmt.Fprintln(info,err);continue}
            }
        }else{
            statement.WriteString(input.Text());statement.WriteByte('\n')
            if statement.Len()>256<<10{return errors.New("SQL statement exceeds 256 KiB")}
            if !postgresComplete(statement.String()){continue}
            query=statement.String();statement.Reset()
        }
        reply,err:=c.Call(ctx,database.Request{Method:"query",SessionID:id,SQL:query})
        if err!=nil{if !interactive{return err};fmt.Fprintln(info,err);continue}
        if reply.Result!=nil{if err:=printPostgres(out,*reply.Result,mode);err!=nil{return err}}
    }
    if err:=input.Err();err!=nil{return err}
    if statement.Len()!=0{return errors.New("incomplete SQL statement")}
    return nil
}
