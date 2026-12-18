package database

import (
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "strings"
)

// ConnectionError carries only locally classified diagnostics, not driver text.
type ConnectionError struct{sqlState string;Code string;Message string;Target Target;Certificate *CertificateChecks;fingerprint string}
func(e *ConnectionError)Error()string{
    switch e.Code{
    case "tls_unsupported":if e.Target.Provider=="postgresql"{return "PostgreSQL server declined TLS; authentication was not attempted"};return "MySQL handshake received; server does not support TLS; authentication was not attempted"
    case "tls_certificate":return "database TLS certificate verification failed; check the certificate hostname, expiry and trust chain. For a private CA, provide --ca /path/to/ca.pem"
    case "tls_handshake":return "database TLS handshake failed; check the server TLS settings and logs"
    case "tls_required":return "server did not advertise TLS for a device with a trusted certificate or CA; authentication was not attempted"
    }
    return e.Message
}
func connectionFailure(message string)error{return &ConnectionError{Code:"connection_failed",Message:message}}
func(e *ConnectionError)RetryCommand()string{
    host:=e.Target.Host;if strings.Contains(host,":"){host="["+host+"]"}
    quote:=func(value string)string{return "'"+strings.ReplaceAll(value,"'","'\"'\"'")+"'"}
    engine:="mysql";if e.Target.Provider=="postgresql"{engine="postgresql"}
    command:=fmt.Sprintf("janus spawn %s %s -p %d --tls disabled",engine,quote(e.Target.User+"@"+host),e.Target.Port)
    if e.Target.Database!=""{command+=" --database "+quote(e.Target.Database)}
    return command
}
type StartupError struct{Diagnostic *ConnectionError;Pending bool}
func(e *StartupError)Error()string{return e.Diagnostic.Error()}
type startupFailure struct{Code string `json:"startupError"`;Message string `json:"message,omitempty"`;Certificate *CertificateChecks `json:"certificate,omitempty"`}
// The owner emits a single readiness failure record. Only the parent renders it.
func WriteStartupFailure(output io.Writer,err error)error{
    failure:=startupFailure{Code:"approval_or_connection_failed"}
    var connection *ConnectionError
    if errors.As(err,&connection){
        failure.Code=connection.Code
        if connection.Code=="connection_failed"{failure.Message=connection.Message}
        if connection.Code=="tls_certificate"{failure.Certificate=connection.Certificate}
    }
    return json.NewEncoder(output).Encode(failure)
}
func parseStartupFailure(line string,target Target,pending bool)error{
    failure:=startupFailure{}
    if len(line)>8192||json.Unmarshal([]byte(line),&failure)!=nil{failure.Code="approval_or_connection_failed"}
    diagnostic:=&ConnectionError{Code:failure.Code,Target:target}
    switch failure.Code{
    case "tls_unsupported","tls_handshake","tls_required":
    case "tls_certificate":
        diagnostic.Certificate=failure.Certificate
    case "connection_failed":
        if failure.Message!=""&&len(failure.Message)<=4096&&!strings.ContainsAny(failure.Message,"\r\n\x1b"){diagnostic.Message=failure.Message}else{diagnostic.Message="Database connection failed; check connection settings."}
    default:diagnostic.Code="approval_or_connection_failed";diagnostic.Message="Database approval or connection failed; verify native approval and connection settings."
    }
    return &StartupError{Diagnostic:diagnostic,Pending:pending}
}
