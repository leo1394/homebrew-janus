// Package database owns authenticated SQL connections. Secrets must never cross
// the public session interface or be included in errors and diagnostics.
package database

import (
    "context"
    "crypto/tls"
    "crypto/x509"
    "database/sql"
    "encoding/hex"
    "errors"
    "io"
    "log"
    "net"
    "strconv"
    "strings"
    "syscall"
    "time"

    mysql "github.com/go-sql-driver/mysql"
)

type Target struct {
    Provider string `json:"provider,omitempty"`
    Host string `json:"host"`
    Port int `json:"port"`
    User string `json:"user"`
    Database string `json:"database"`
    TLSMode string `json:"tlsMode,omitempty"`
    TLSPin string `json:"-"`
    CAPEM string `json:"caPEM,omitempty"`
}

// Open is called only by the trusted owner process after native approval.
// A CA is frozen into the approved target, not loaded from a mutable path later.
func Open(ctx context.Context,target Target,password []byte)(*sql.DB,error){
    roots,err:=targetRoots(target);if err!=nil{return nil,err}
    if target.Provider=="postgresql"{return openPostgres(ctx,target,password,roots)}
    if target.Provider!=""&&target.Provider!="mysql"{return nil,errors.New("unsupported database engine")}
    config:=mysql.NewConfig()
    config.Logger=log.New(io.Discard,"",0)
    config.Net="tcp";config.Addr=net.JoinHostPort(target.Host,strconv.Itoa(target.Port))
    config.User=target.User;config.Passwd=string(password);config.DBName=target.Database
    if target.TLSMode!="disabled"{
        config.TLS=&tls.Config{MinVersion:tls.VersionTLS12,ServerName:target.Host,RootCAs:roots}
        if target.TLSPin!=""{bindCertificate(config.TLS,target.TLSPin)}
    }
    config.Timeout=15*time.Second;config.ReadTimeout=60*time.Second;config.WriteTimeout=15*time.Second
    config.AllowAllFiles=false;config.AllowCleartextPasswords=false;config.MultiStatements=false
    connector,err:=mysql.NewConnector(config);if err!=nil{return nil,errors.New("invalid database configuration")}
    db:=sql.OpenDB(connector)
    // Idle connection state must not leak across interactive sessions. Each
    // session owns a dedicated connection until close; no cross-session reuse.
    db.SetMaxIdleConns(0);db.SetMaxOpenConns(8)
    if err:=db.PingContext(ctx);err!=nil{db.Close();return nil,connectionError(target,err)}
    return db,nil
}

// Report only classified facts, never raw driver messages (which may contain
// account names or server-supplied content). TLS is never downgraded here.
func connectionError(target Target,err error)error{
    if errors.Is(err,mysql.ErrNoTLS){
        if target.TLSPin!=""||target.CAPEM!=""{return &ConnectionError{Code:"tls_required",Target:target}}
        return &ConnectionError{Code:"tls_unsupported",Target:target}
    }
    if target.TLSMode!="disabled"{
        if failure:=certificateFailure(target,err);failure!=nil{return failure}
        var record tls.RecordHeaderError;var alert tls.AlertError
        if errors.As(err,&record)||errors.As(err,&alert)||strings.HasPrefix(err.Error(),"tls: ")||strings.HasPrefix(err.Error(),"remote error: tls: "){
            return &ConnectionError{Code:"tls_handshake",Target:target}
        }
    }
    var server *mysql.MySQLError
    if errors.As(err,&server){switch server.Number{
    case 1045,1698:return connectionFailure("database authentication rejected (MySQL error "+strconv.Itoa(int(server.Number))+"); check the account/password in the native approval window and ask the administrator to verify login permissions and authentication plugin")
    case 1044:return connectionFailure("database access denied (MySQL error 1044); check the account's grants for the selected database")
    case 1049:return connectionFailure("database does not exist (MySQL error 1049); check --database or omit it to connect without selecting a database")
    };return connectionFailure("database server rejected the connection (MySQL error "+strconv.Itoa(int(server.Number))+"); ask the administrator to check the server configuration")}
    if errors.Is(err,syscall.ECONNREFUSED){return connectionFailure("database TCP connection refused; check the host/port, database listener and firewall")}
    var dns *net.DNSError;if errors.As(err,&dns){return connectionFailure("database hostname resolution failed; check the hostname, DNS and VPN connection")}
    var network net.Error;if errors.As(err,&network)&&network.Timeout(){return connectionFailure("database connection or handshake timed out; check network/VPN, firewall and server responsiveness")}
    return connectionFailure("database connection failed; TLS/network/authentication cause could not be classified. Check server logs and connection settings; TLS was not automatically disabled")
}

func ValidateTarget(target Target)error{_,err:=targetRoots(target);return err}
func targetRoots(target Target)(*x509.CertPool,error){
    if target.Host==""||target.User==""||target.Port<1||target.Port>65535{return nil,errors.New("invalid database target")}
    if target.TLSMode!=""&&target.TLSMode!="auto"&&target.TLSMode!="verify"&&target.TLSMode!="disabled"{return nil,errors.New("invalid TLS mode")};if target.TLSMode=="disabled"&&target.CAPEM!=""{return nil,errors.New("CA cannot be used with disabled TLS")}
    if target.TLSPin!=""{
        if _,err:=hex.DecodeString(target.TLSPin);err!=nil||len(target.TLSPin)!=64||target.TLSMode!="auto"||target.CAPEM!=""{return nil,errors.New("invalid database TLS fingerprint")}
    }
    roots,err:=x509.SystemCertPool();if err!=nil{roots=x509.NewCertPool()}
    if target.CAPEM!=""{roots=x509.NewCertPool();if len(target.CAPEM)>65536||!roots.AppendCertsFromPEM([]byte(target.CAPEM)){return nil,errors.New("invalid database CA certificate")}}
    return roots,nil
}
