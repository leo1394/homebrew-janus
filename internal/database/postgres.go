package database

import (
    "context"
    "crypto/tls"
    "crypto/x509"
    "database/sql"
    "errors"
    "fmt"
    "net"
    "regexp"
    "strings"
    "time"
    "unicode/utf8"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgconn"
    "github.com/jackc/pgx/v5/stdlib"
)

var pgNoTLS=errors.New("PostgreSQL declined TLS")

// pgx treats every non-S response as a refusal. Only an explicit N to
// SSLRequest may offer a user-confirmed exception, never malformed traffic.
type pgTLSResponse struct{net.Conn;seen bool}
func(c *pgTLSResponse)Read(b []byte)(int,error){
    n,err:=c.Conn.Read(b)
    if !c.seen&&n>0{
        c.seen=true
        if b[0]=='N'{return 0,pgNoTLS}
    }
    return n,err
}

func postgresConfig(t Target,password []byte,roots *x509.CertPool)(*pgx.ConnConfig,error){
    if t.Database==""||len(t.Database)>63||strings.ContainsRune(t.Database,0)||strings.ContainsAny(t.Host,"/,")||len(password)==0{return nil,errors.New("invalid PostgreSQL target")}
    // Parse only a fixed configuration. No credentials or caller strings in a DSN.
    // The placeholder prevents password-file lookup even before fields are replaced.
    cfg,err:=pgx.ParseConfig("host=localhost port=5432 user=janus dbname=postgres password=unused sslmode=disable sslcertmode=disable servicefile=/dev/null passfile=/dev/null connect_timeout=15 target_session_attrs=any sslnegotiation=postgres channel_binding=prefer")
    if err!=nil{return nil,errors.New("invalid PostgreSQL client configuration; check PG environment overrides")}
    cfg.Host=t.Host;cfg.Port=uint16(t.Port);cfg.User=t.User;cfg.Database=t.Database
    cfg.Password=string(password);cfg.Fallbacks=nil
    cfg.RuntimeParams=map[string]string{"application_name":"Janus Confidential CLI","client_encoding":"UTF8","standard_conforming_strings":"on"}
    cfg.DefaultQueryExecMode=pgx.QueryExecModeExec
    cfg.ConnectTimeout=15*time.Second
    if t.TLSMode!="disabled"{
        cfg.TLSConfig=&tls.Config{MinVersion:tls.VersionTLS12,ServerName:t.Host,RootCAs:roots}
        if t.TLSPin!=""{bindCertificate(cfg.TLSConfig,t.TLSPin)}
        dial:=cfg.DialFunc
        cfg.DialFunc=func(ctx context.Context,network,address string)(net.Conn,error){
            c,err:=dial(ctx,network,address);if err!=nil{return nil,err}
            return &pgTLSResponse{Conn:c},nil
        }
    }
    return cfg,nil
}

func openPostgres(ctx context.Context,t Target,password []byte,roots *x509.CertPool)(*sql.DB,error){
    cfg,err:=postgresConfig(t,password,roots);if err!=nil{return nil,err}
    db:=stdlib.OpenDB(*cfg)
    db.SetMaxIdleConns(0);db.SetMaxOpenConns(8)
    check,cancel:=context.WithTimeout(ctx,20*time.Second);defer cancel()
    if err=db.PingContext(check);err==nil{return db,nil}
    db.Close()
    if errors.Is(err,pgNoTLS){
        code:="tls_unsupported";if t.TLSPin!=""||t.CAPEM!=""{code="tls_required"}
        return nil,&ConnectionError{Code:code,Target:t}
    }
    if code:=pgErrorCode(err);code!=""{
        message:=map[string]string{"28P01":"authentication failed","28000":"login rejected","3D000":"database does not exist; check --database","42501":"permission denied","53300":"connection limit reached","57P03":"server is not accepting connections"}[code]
        if message==""{message="connection rejected"}
        return nil,&ConnectionError{Code:"connection_failed",sqlState:code,Message:"PostgreSQL "+message+" (SQLSTATE "+code+")"}
    }
    return nil,connectionError(t,err)
}

var pgState=regexp.MustCompile("^[0-9A-Z]{5}$")
func pgErrorCode(err error)string{
    var failure *pgconn.PgError
    if errors.As(err,&failure)&&pgState.MatchString(failure.Code){return failure.Code}
    return ""
}

// Use the extended protocol even without parameters. The server parses one
// statement, returns text values and reports transaction state after completion.
func postgresQuery(ctx context.Context,c *sql.Conn,statement string)(Result,error){
    var result Result
    err:=c.Raw(func(driver any)error{
        conn,ok:=driver.(*stdlib.Conn);if !ok{return errors.New("unexpected PostgreSQL driver")}
        pg:=conn.Conn().PgConn()
        rows:=pg.ExecParams(ctx,statement,nil,nil,nil,[]int16{0})
        defer rows.Close()
        for _,field:=range rows.FieldDescriptions(){result.Columns=append(result.Columns,string(field.Name))}
        if len(result.Columns)>1024{return errors.New("query has too many columns")}
        size:=0
        for rows.NextRow(){
            values:=rows.Values()
            if len(values)!=len(result.Columns){return errors.New("invalid PostgreSQL row")}
            if len(result.Rows)>=1000{result.Truncated=true;break}
            row:=make([]*string,len(values))
            for i,b:=range values{
                if b==nil{continue}
                size+=len(b)
                if size>1<<20{result.Truncated=true;break}
                if !utf8.Valid(b){return errors.New("invalid PostgreSQL text encoding")}
                v:=string(b);row[i]=&v
            }
            if result.Truncated{break}
            result.Rows=append(result.Rows,row)
        }
        tag,err:=rows.Close()
        if err!=nil{
            if code:=pgErrorCode(err);code!=""{return fmt.Errorf("PostgreSQL SQLSTATE %s; statement was not retried",code)}
            return errors.New("PostgreSQL connection interrupted; outcome unknown; statement was not retried")
        }
        result.Command=tag.String()
        return nil
    })
    if err!=nil{return Result{},err}
    return result,nil
}

func postgresIdle(c *sql.Conn)bool{
    return c.Raw(func(driver any)error{
        pg,ok:=driver.(*stdlib.Conn)
        if !ok||pg.Conn().PgConn().TxStatus()!='I'{return errors.New("transaction active")}
        return nil
    })==nil
}
