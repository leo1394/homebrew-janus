package database

import (
    "crypto/tls"
    "crypto/x509"
    "errors"
    "fmt"
    "net"
    "strings"
    "syscall"
    "testing"

    mysql "github.com/go-sql-driver/mysql"
)

func TestConnectionDiagnostics(t *testing.T){
    target:=Target{Host:"db.example",Port:3307,User:"private-account"}
    cases:=[]struct{err error;want string}{
        {fmt.Errorf("wrapped: %w",mysql.ErrNoTLS),"server does not support TLS"},
        {x509.UnknownAuthorityError{},"--ca /path/to/ca.pem"},
        {x509.HostnameError{},"certificate verification failed"},
        {&tls.CertificateVerificationError{Err:errors.New("private platform error")},"certificate verification failed"},
        {fmt.Errorf("wrapped: %w",tls.RecordHeaderError{Msg:"private-secret"}),"TLS handshake failed"},
        {errors.New("remote error: tls: private-secret"),"TLS handshake failed"},
        {&mysql.MySQLError{Number:1045,Message:"private-account private-secret"},"authentication rejected"},
        {&mysql.MySQLError{Number:1044},"access denied"},
        {&mysql.MySQLError{Number:1049},"does not exist"},
        {&net.OpError{Op:"dial",Net:"tcp",Err:syscall.ECONNREFUSED},"TCP connection refused"},
        {&net.DNSError{Err:"private-secret",Name:"private-account"},"hostname resolution failed"},
        {errors.New("private-secret"),"could not be classified"},
    }
    for _,tc:=range cases{
        got:=connectionError(target,tc.err).Error()
        if !strings.Contains(got,tc.want){t.Errorf("missing %q: %s",tc.want,got)}
        if strings.Contains(got,"private-account")||strings.Contains(got,"private-secret"){t.Fatal("raw credentials leaked")}
        if !errors.Is(tc.err,mysql.ErrNoTLS)&&strings.Contains(got,"--tls disabled"){t.Fatal("suggested downgrade without handshake evidence")}
    }
}

func TestTLSRetryCommandUsesApprovedTargetAndShellQuoting(t *testing.T){
    err:=connectionError(Target{Host:"2001:db8::1",Port:3307,User:"fixture",Database:"reports'archive"},mysql.ErrNoTLS)
    var diagnostic *ConnectionError;if !errors.As(err,&diagnostic){t.Fatal("missing typed diagnostic")}
    want:="janus spawn mysql 'fixture@[2001:db8::1]' -p 3307 --tls disabled --database 'reports'\"'\"'archive'"
    if diagnostic.RetryCommand()!=want{t.Fatal("retry command lost target or shell quoting")}
}
