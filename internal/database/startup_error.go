package database

import (
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "strings"
)

// ConnectionError carries only locally classified diagnostics, not driver text.
type ConnectionError struct{Code string;Message string;Target Target}
func(e *ConnectionError)Error()string{if e.Code=="tls_unsupported"{return "MySQL handshake received; server does not support TLS; authentication was not attempted"};return e.Message}
func connectionFailure(message string)error{return &ConnectionError{Code:"connection_failed",Message:message}}
func(e *ConnectionError)RetryCommand()string{
    host:=e.Target.Host;if strings.Contains(host,":"){host="["+host+"]"}
    quote:=func(value string)string{return "'"+strings.ReplaceAll(value,"'","'\"'\"'")+"'"}
    command:=fmt.Sprintf("janus spawn mysql %s -p %d --tls disabled",quote(e.Target.User+"@"+host),e.Target.Port)
    if e.Target.Database!=""{command+=" --database "+quote(e.Target.Database)}
    return command
}
type StartupError struct{Diagnostic *ConnectionError;Pending bool}
func(e *StartupError)Error()string{return e.Diagnostic.Error()}
type startupFailure struct{Code string `json:"startupError"`;Message string `json:"message,omitempty"`}
// The owner emits a single readiness failure record. Only the parent renders it.
func WriteStartupFailure(output io.Writer,err error)error{
    failure:=startupFailure{Code:"approval_or_connection_failed"}
    var connection *ConnectionError
    if errors.As(err,&connection){failure.Code=connection.Code;failure.Message=connection.Message}
    return json.NewEncoder(output).Encode(failure)
}
func parseStartupFailure(line string,target Target,pending bool)error{
    failure:=startupFailure{}
    if len(line)>8192||json.Unmarshal([]byte(line),&failure)!=nil{failure.Code="approval_or_connection_failed"}
    diagnostic:=&ConnectionError{Code:failure.Code,Target:target}
    switch failure.Code{
    case "tls_unsupported":
    case "connection_failed":
        if failure.Message!=""&&len(failure.Message)<=4096&&!strings.ContainsAny(failure.Message,"\r\n\x1b"){diagnostic.Message=failure.Message}else{diagnostic.Message="Database connection failed; check connection settings."}
    default:diagnostic.Code="approval_or_connection_failed";diagnostic.Message="Database approval or connection failed; verify native approval and connection settings."
    }
    return &StartupError{Diagnostic:diagnostic,Pending:pending}
}
