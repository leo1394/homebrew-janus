package cli

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "strings"
    "time"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/sessionserve"
    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func mysqlAccount(s store.Store,p janus.Profile)(store.Account,error){return s.Account(p.AccountID)}
func connectMySQL(cmd *cobra.Command,r database.Runtime,p janus.Profile)error{
    a,err:=mysqlAccount(r.Store,p);if err!=nil{return err};path,err:=r.Ensure(cmd.Context(),&p,a,false,false);if err!=nil{return reportMySQLStartup(cmd,err)};c,id,err:=openMySQLClient(cmd.Context(),p,path);if err!=nil{return err};defer c.Close()
    refreshMySQLList(cmd,r,p,path)
    return mysqlProfileREPL(cmd,r,p,path,c,id)
}
func postgresAlias(s string)bool{return s=="postgresql"||s=="postgres"||s=="pg"}
func spawnMySQL(cmd *cobra.Command,r database.Runtime,args []string)error{return spawnDatabase(cmd,r,args,"mysql")}
func spawnDatabase(cmd *cobra.Command,r database.Runtime,args []string,provider string)error{
    engine,defaultPort,description:="MySQL",3306,"Optional initial database; omit to connect without selecting one"
    if provider=="postgresql"{engine,defaultPort,description="PostgreSQL",5432,"Initial database (default: login role, then postgres only if missing)"}
    var port int;var name,ca,tlsMode string;var noClient bool
    sub:=&cobra.Command{Use:"mysql USER@HOST [flags]",Short:"Connect to MySQL with automatic TLS negotiation.",Long:"Authenticate and register or reuse a MySQL device, then ask whether to enter the SQL client. Enter, y or yes enters; n or no exits. Use --no-client to skip the SQL client prompt.\n\nNew devices verify TLS first. Confirm exceptions in the native window for this connection or remember them for this device. A changed certificate needs approval again. Saved devices reuse their settings. Pass --tls auto to try upgrading a saved plaintext device. Use --tls verify or --ca to require certificate validation.",Example:"  janus spawn mysql user@db.example.com -p 3306\n  janus spawn mysql user@db.example.com -d app\n  janus spawn mysql user@db.example.com --ca /path/to/ca.pem\n  janus spawn mysql user@db.example.com --tls auto\n  janus spawn mysql user@db.example.com --tls verify\n  janus spawn mysql user@db.example.com --tls disabled\n  janus spawn mysql --no-client user@db.example.com -p 3306",Args:cobra.ExactArgs(1),SilenceUsage:true,SilenceErrors:true,RunE:func(sub *cobra.Command,args []string)error{
        at:=strings.LastIndex(args[0],"@");if at<=0{return errors.New("expected USER@HOST")};user,host:=args[0][:at],strings.Trim(args[0][at+1:],"[]")
        implicit:=provider=="postgresql"&&!sub.Flags().Changed("database")
        if implicit{name=user}else if sub.Flags().Changed("database")&&name==""{return errors.New("--database requires a nonempty database name")}
        pem:="";if ca!=""{f,err:=os.Open(ca);if err!=nil{return err};data,err:=io.ReadAll(io.LimitReader(f,65537));f.Close();if err!=nil||len(data)>65536{return errors.New("CA file is too large or unreadable")};pem=string(data)}
        if ca!=""&&pem==""{return errors.New("empty CA file")}
        if tlsMode=="auto"&&ca!=""{tlsMode="verify"}
        if err:=database.ValidateTarget(database.Target{Provider:provider,Host:host,User:user,Port:port,Database:name,CAPEM:pem,TLSMode:tlsMode});err!=nil{return err}
        p,a,pending,err:=r.Store.PrepareDatabase(provider,user,host,port,name,pem,tlsMode);if err!=nil{return err}
        upgradeTLS:=sub.Flags().Changed("tls")&&tlsMode=="auto"&&p.DatabaseTLS=="disabled"
        path,err:=r.EnsureSpawn(sub.Context(),&p,a,pending,upgradeTLS,implicit);if err!=nil{return reportMySQLStartup(sub,err)}
        var client *database.Client;var id string
        if p.IsPostgreSQL(){refreshPGList(sub,r,p,path)}else{
            if name!=""{
                client,id,err=openMySQLClient(sub.Context(),p,path);if err!=nil{return err}
                defer client.Close()
            }
            refreshMySQLList(sub,r,p,path)
        }
        status:="Connected. Saved "+engine+" device reused.";if pending{status="Connected. "+engine+" device registered."}
        if implicit&&p.Database!=name{status="Login role database does not exist. Connected to PostgreSQL database postgres."}
        fmt.Fprintln(sub.ErrOrStderr(),terminal.New(sub.ErrOrStderr()).Success(status))
        enter,err:=confirmDatabaseClient(sub,noClient,engine);if err!=nil{return err};if !enter{return nil}
        if p.IsPostgreSQL(){return postgresREPL(sub,r,p,path)}
        if client==nil{
            client,id,err=openMySQLClient(sub.Context(),p,path);if err!=nil{return err}
            defer client.Close()
        }
        return mysqlProfileREPL(sub,r,p,path,client,id)
    }}
    if provider=="postgresql"{
        sub.Use="postgresql USER@HOST [flags]";sub.Aliases=[]string{"postgres","pg"}
        sub.Short="Connect to a PostgreSQL database"
        sub.Long="Register or reuse a PostgreSQL device. Aliases: postgres, pg. TLS is verified before any exception is offered. Use --no-client to skip the interactive prompt."
        sub.Example="  janus spawn postgres analyst@db.example.com\n  janus spawn postgres analyst@db.example.com -d app\n  janus spawn pg analyst@db.example.com --database app"
    }
    sub.Flags().BoolVar(&noClient,"no-client",false,"Authenticate and register or reuse the device without opening the SQL client")
    sub.Flags().IntVarP(&port,"port","p",defaultPort,engine+" port")
    sub.Flags().StringVarP(&name,"database","d","",description)
    sub.Flags().StringVar(&tlsMode,"tls","auto","TLS mode: auto (verify first and ask before exceptions), verify (strict) or disabled (unencrypted)")
    sub.Flags().StringVar(&ca,"ca","","PEM CA certificate; defaults to system trust")
    sub.SetIn(cmd.InOrStdin());sub.SetOut(cmd.OutOrStdout());sub.SetErr(cmd.ErrOrStderr());sub.SetArgs(args);return commandError("janus spawn "+provider,sub.ExecuteContext(cmd.Context()))
}
// Read exactly the answer line so piped SQL remains available to the REPL,
// and keep the original file reader for interactive terminal detection.
func confirmMySQLClient(cmd *cobra.Command,noClient bool)(bool,error){return confirmDatabaseClient(cmd,noClient,"MySQL")}
func confirmDatabaseClient(cmd *cobra.Command,noClient bool,engine string)(bool,error){
    if noClient{return false,nil}
    for{
        fmt.Fprint(cmd.ErrOrStderr(),"Enter the "+engine+" client? [Y/n]: ")
        var answer strings.Builder;var one [1]byte
        for{
            _,err:=io.ReadFull(cmd.InOrStdin(),one[:]);if err==io.EOF{return false,nil};if err!=nil{return false,err}
            if one[0]=='\n'{break};if answer.Len()>=64{return false,errors.New("answer is too long; use y/yes or n/no")};answer.WriteByte(one[0])
        }
        switch strings.ToLower(strings.TrimSpace(answer.String())){
        case "","y","yes":return true,nil
        case "n","no":return false,nil
        default:fmt.Fprintln(cmd.ErrOrStderr(),"Please enter y/yes or n/no (Enter defaults to yes).")
        }
    }
}
func openMySQLClient(ctx context.Context,p janus.Profile,path string)(*database.Client,string,error){
    c,err:=database.Dial(ctx,path);if err!=nil{return nil,"",err}
    request:=database.Request{Method:"open"}
    if p.Database!=""{request.Method="open-mysql";request.Database=p.Database}
    reply,err:=c.Call(ctx,request)
    if err!=nil{c.Close();return nil,"",err}
    if reply.DeviceID!=p.ID||reply.Binding!=database.Binding(p)||reply.Session==nil||reply.Session.Database!=p.Database{
        c.Close();return nil,"",errors.New("MySQL session binding mismatch")
    }
    return c,reply.Session.ID,nil
}
func refreshMySQLList(cmd *cobra.Command,r database.Runtime,p janus.Profile,path string){
    if err:=r.RefreshProfile(cmd.Context(),p,path,"","");err!=nil{
        fmt.Fprintln(cmd.ErrOrStderr(),"Warning: MySQL database list was not refreshed. Retry with janus profile DEVICE_ID --refresh.")
    }
}
func mysqlProfileREPL(cmd *cobra.Command,r database.Runtime,p janus.Profile,path string,c *database.Client,id string)error{
    ctx,cancel:=context.WithCancel(cmd.Context());defer cancel()
    if !mysqlProfileFresh(r.Store,p){go func(){_ = refreshAllDatabases(ctx,r.Store,r,p,path)}()}
    fmt.Fprintln(cmd.ErrOrStderr(),"MySQL session. End SQL with ';'. Use \\q to exit. Statements are never automatically retried.")
    scanner:=bufio.NewScanner(cmd.InOrStdin());scanner.Buffer(make([]byte,4096),256<<10);var statement strings.Builder
    interactive:=false;if f,ok:=cmd.InOrStdin().(*os.File);ok{interactive=term.IsTerminal(int(f.Fd()))}
    for{
        if interactive{prompt:="mysql> ";if statement.Len()>0{prompt="    -> "};fmt.Fprint(cmd.ErrOrStderr(),prompt)}
        if !scanner.Scan(){break}
        line:=scanner.Text();if statement.Len()==0&&(strings.TrimSpace(line)=="\\q"||strings.TrimSpace(line)=="exit"){return nil}
        statement.WriteString(line);statement.WriteByte('\n');if statement.Len()>256<<10{return errors.New("SQL statement exceeds 256 KiB")}
        if !sqlComplete(statement.String()){continue}
        reply,err:=c.Call(cmd.Context(),database.Request{Method:"query",SessionID:id,SQL:statement.String()});statement.Reset()
        if err!=nil{fmt.Fprintln(cmd.ErrOrStderr(),err);continue}
        if reply.Result!=nil{if err:=json.NewEncoder(cmd.OutOrStdout()).Encode(reply.Result);err!=nil{return err}}
    }
    if err:=scanner.Err();err!=nil{return err};if strings.TrimSpace(statement.String())!=""{return errors.New("incomplete SQL; terminate the statement with ';'")};return nil
}
// A terminator must be outside quoted literals and comments. SQL is never split
// and replayed: the driver independently rejects multiple statements.
func sqlComplete(s string)bool{return statementComplete(s,false)}
func statementComplete(s string,sqlite bool)bool{
    var quote byte;line,block:=false,false;last:=byte(0)
    for i:=0;i<len(s);i++{c:=s[i]
        if line{if c=='\n'{line=false};continue};if block{if c=='*'&&i+1<len(s)&&s[i+1]=='/'{block=false;i++};continue}
        if quote!=0{if !sqlite&&c=='\\'{i++;continue};if c==quote{if i+1<len(s)&&s[i+1]==quote{i++}else{quote=0}};continue}
        if sqlite&&c=='['{quote=']';last=c;continue};if !sqlite&&c=='#'{line=true;continue};if c=='-'&&i+1<len(s)&&s[i+1]=='-'&&(sqlite||i+2<len(s)&&s[i+2]<=' '){line=true;i++;continue};if c=='/'&&i+1<len(s)&&s[i+1]=='*'{block=true;i++;continue}
        if c=='\''||c=='"'||c=='`'{quote=c;last=c;continue};if c>' '{last=c}
    };return quote==0&&!block&&last==';'
}
func addMySQLCommands(root *cobra.Command,r database.Runtime){
    root.AddCommand(&cobra.Command{Use:"__mysql-owner",Aliases:[]string{"__postgresql-owner"},Hidden:true,Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{var start database.Startup;decoder:=json.NewDecoder(io.LimitReader(cmd.InOrStdin(),100<<10));decoder.DisallowUnknownFields();if err:=decoder.Decode(&start);err!=nil{return errors.New("invalid database startup")};if err:=r.RunOwner(cmd.Context(),start);err!=nil{if writeErr:=database.WriteStartupFailure(cmd.OutOrStdout(),err);writeErr!=nil{return writeErr};return &reportedBatchError{"database owner startup failed"}};return nil}})
    session:=&cobra.Command{Use:"session",Short:"Manage PostgreSQL, MySQL, CLI provider and website authenticated sessions."}
    var idleTimeout time.Duration
    serve:=&cobra.Command{Use:"serve",Short:"Serve CLI identity, read-only PostgreSQL and authorized MySQL operations over stdio.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{return sessionserve.Serve(cmd.Context(),r.Store,r.Namespace,cmd.InOrStdin(),cmd.OutOrStdout(),idleTimeout)}}
    serve.Flags().DurationVar(&idleTimeout,"idle-timeout",15*time.Minute,"Idle authorization timeout (5m to 1h); successful operations reset it")
    session.AddCommand(serve)
    session.AddCommand(&cobra.Command{Use:"list",Short:"List managed PostgreSQL, MySQL, CLI provider and website sessions as JSON.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{return databaseSessionCommand(cmd,r,"list","")}})
    for _,method:=range []string{"close","revoke"}{method:=method;session.AddCommand(&cobra.Command{Use:method+" SESSION_ID",Short:"Revoke a managed authorization and cancel pending operations; website login may remain active.",Args:cobra.ExactArgs(1),RunE:func(cmd *cobra.Command,args []string)error{return databaseSessionCommand(cmd,r,method,args[0])}})}
    root.AddCommand(session)
}

func reportCertificateChecks(out io.Writer,style terminal.Style,diagnostic *database.ConnectionError){
    fmt.Fprintln(out,style.Failure("Connection failed: TLS certificate verification failed."))
    fmt.Fprint(out,"\nDiagnostics:\n")
    row:=func(label string,status database.CertificateCheck,passed,failed string){
        mark,value:=style.Pending("—"),"Unknown"
        switch status{
        case database.CheckPassed:mark,value=style.Success("✔︎"),passed
        case database.CheckFailed:mark,value=style.Failure("✘"),failed
        case database.CheckExpired:mark,value=style.Failure("✘"),"Expired"
        case database.CheckNotYetValid:mark,value=style.Failure("✘"),"Not yet valid"
        case database.CheckUntrusted:mark,value=style.Failure("✘"),"Untrusted certificate chain"
        }
        fmt.Fprintf(out,"  %s %-20s%s\n",mark,label,value)
    }
    row("TCP connection",database.CheckPassed,fmt.Sprintf("Connected on port %d",diagnostic.Target.Port),"")
    engine:="MySQL";if diagnostic.Target.Provider=="postgresql"{engine="PostgreSQL"}
    row(engine+" handshake",database.CheckPassed,"Received","")
    row("TLS support",database.CheckPassed,"Available","")
    checks:=diagnostic.Certificate
    if checks==nil{checks=&database.CertificateChecks{}}
    row("Certificate dates",checks.Validity,"Valid","Invalid")
    row("Certificate trust",checks.Trust,"Trusted","Certificate chain validation failed")
    mismatch:="Hostname not covered by certificate"
    if net.ParseIP(diagnostic.Target.Host)!=nil{mismatch="IP address not covered by certificate"}
    row("Host verification",checks.Host,"Matched",mismatch)
    fmt.Fprintf(out,"  %s %-20sNot attempted\n",style.Pending("—"),"Authentication")
    fmt.Fprint(out,"\nNext steps:\n")
    if checks.Validity==database.CheckExpired||checks.Validity==database.CheckNotYetValid{fmt.Fprintln(out,"  Check the system clock and the server certificate validity period.")}
    if checks.Host==database.CheckFailed{
        if checks.NoHostNames{
            fmt.Fprintln(out,"  The certificate has no DNS or IP subject alternative names. Issue a new certificate covering the connection address.")
        }else{fmt.Fprintln(out,"  Use a hostname listed in the certificate or issue a certificate with a matching DNS or IP subject alternative name.")}
    }
    if checks.Trust!=database.CheckPassed{fmt.Fprintln(out,"  Check the server certificate chain. For a private CA, provide --ca /path/to/ca.pem.")}
    if checks.Host!=database.CheckFailed&&checks.Trust==database.CheckPassed{fmt.Fprintln(out,"  Check the server certificate and the system trust policy.")}
}

func reportMySQLStartup(cmd *cobra.Command,err error)error{
    var failure *database.StartupError;if !errors.As(err,&failure){return err}
    out:=cmd.ErrOrStderr();style:=terminal.New(out);diagnostic:=failure.Diagnostic
    engine:="MySQL";if diagnostic.Target.Provider=="postgresql"{engine="PostgreSQL"}
    switch diagnostic.Code{
    case "tls_certificate":reportCertificateChecks(out,style,diagnostic)
    case "tls_required":
        fmt.Fprintln(out,style.Failure("Connection failed: the saved or supplied certificate requires TLS."))
        fmt.Fprintln(out,"The server did not advertise TLS. Check the endpoint and server settings. Authentication was not attempted.")
    case "tls_handshake":
        fmt.Fprintln(out,style.Failure("Connection failed: "+engine+" TLS handshake failed."))
        fmt.Fprint(out,"\nNext steps:\n  Check the server TLS settings, supported protocols (TLS 1.2 or later) and server logs.\n")
    case "tls_unsupported":
        fmt.Fprintln(out,style.Failure("Connection failed: the "+engine+" server does not support TLS."))
        fmt.Fprint(out,"\nDiagnostics:\n")
        fmt.Fprintf(out,"  %s TCP connection   Connected on port %d\n",style.Success("✔︎"),diagnostic.Target.Port)
        fmt.Fprintf(out,"  %s "+engine+" handshake  Received\n",style.Success("✔︎"))
        fmt.Fprintf(out,"  %s TLS support      Not available\n",style.Failure("✘"))
        fmt.Fprintf(out,"  %s Authentication   Not attempted\n",style.Pending("—"))
        fmt.Fprint(out,"\nNext steps:\n  Enable TLS on the server (recommended), or explicitly allow\n  an unencrypted connection:\n\n")
        fmt.Fprintln(out,"  "+style.Identifier(diagnostic.RetryCommand()))
        fmt.Fprintln(out,"\n"+style.Warning("Warning: disabling TLS leaves database traffic unencrypted."))
    default:renderFailure(out,diagnoseFailure(cmd.CommandPath(),diagnostic))
    }
    if failure.Pending{fmt.Fprintln(out,"\nDevice was not registered.")}else{fmt.Fprintln(out,"\nSaved device was not changed.")}
    return &reportedBatchError{"database connection failed"}
}
