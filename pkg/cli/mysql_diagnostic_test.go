package cli

import (
    "bytes"
    "strings"
    "testing"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/database"
)
func TestMySQLStartupReport(t *testing.T){
    for _,pending:=range []bool{false,true}{
        var out bytes.Buffer;cmd:=&cobra.Command{};cmd.SetErr(&out)
        err:=reportMySQLStartup(cmd,&database.StartupError{Pending:pending,Diagnostic:&database.ConnectionError{Code:"tls_unsupported",Target:database.Target{User:"fixture",Host:"db.example",Port:3307}}})
        if !ErrorAlreadyReported(err){t.Fatal("generic footer would be printed")}
        got:=out.String()
        for _,want:=range []string{"Connection failed: the MySQL server does not support TLS.","Diagnostics:","✔︎ TCP connection   Connected on port 3307","✔︎ MySQL handshake  Received","✘ TLS support      Not available","— Authentication   Not attempted","Next steps:","janus spawn mysql 'fixture@db.example' -p 3307 --tls disabled","Warning: disabling TLS leaves database traffic unencrypted."}{if !strings.Contains(got,want){t.Fatal("missing diagnostic",want)}}
        footer:="Saved device was not changed.\n";if pending{footer="Device was not registered.\n"};if !strings.HasSuffix(got,footer){t.Fatal("incorrect registration status")}
        if strings.Contains(got,"<username>")||strings.Contains(got,"Run 'janus help'")||strings.Contains(got,"\x1b"){t.Fatal("placeholder, duplicate help or non-TTY color")}
    }
}

func TestMySQLCertificateReport(t *testing.T){
    for _,tc:=range []struct{host string;pending bool;trust database.CertificateCheck;mismatch,footer string}{
        {"192.0.2.1",true,database.CheckUntrusted,"IP address not covered by certificate","Device was not registered."},
        {"db.example",false,database.CheckPassed,"Hostname not covered by certificate","Saved device was not changed."},
    }{
        var out bytes.Buffer;cmd:=&cobra.Command{};cmd.SetErr(&out)
        checks:=&database.CertificateChecks{Validity:database.CheckPassed,Host:database.CheckFailed,Trust:tc.trust,NoHostNames:tc.pending}
        diagnostic:=&database.ConnectionError{Code:"tls_certificate",Message:"hidden-server-error",Target:database.Target{Host:tc.host,Port:3307,User:"hidden-account",CAPEM:"hidden-CA"},Certificate:checks}
        if !ErrorAlreadyReported(reportMySQLStartup(cmd,&database.StartupError{Pending:tc.pending,Diagnostic:diagnostic})){t.Fatal("duplicate footer")}
        got:=out.String()
        for _,want:=range []string{"TLS certificate verification failed","✔︎ TCP connection","Connected on port 3307","✔︎ MySQL handshake","✔︎ TLS support","✔︎ Certificate dates","Valid","✘ Host verification",tc.mismatch,"— Authentication","Not attempted","subject alternative name",tc.footer}{
            if !strings.Contains(got,want){t.Errorf("missing %q in %s",want,got)}
        }
        if tc.trust==database.CheckUntrusted{
            if !strings.Contains(got,"✘ Certificate trust")||!strings.Contains(got,"Untrusted certificate chain")||!strings.Contains(got,"--ca /path/to/ca.pem")||!strings.Contains(got,"no DNS or IP subject alternative names"){t.Fatal("missing trust failure or remediation guidance")}
        }else if !strings.Contains(got,"✔︎ Certificate trust")||strings.Contains(got,"--ca"){t.Fatal("trusted CA incorrectly reported")}
        for _,bad:=range []string{"--tls disabled","hidden-","\x1b","could not be classified"}{if strings.Contains(got,bad){t.Fatalf("unexpected %q in diagnostic",bad)}}
    }
}

func TestMySQLHandshakeReport(t *testing.T){
    var out bytes.Buffer;cmd:=&cobra.Command{};cmd.SetErr(&out)
    diagnostic:=&database.ConnectionError{Code:"tls_handshake",Message:"private server error"}
    reportMySQLStartup(cmd,&database.StartupError{Diagnostic:diagnostic})
    got:=out.String()
    if !strings.Contains(got,"MySQL TLS handshake failed")||strings.Contains(got,"private")||strings.Contains(got,"--tls disabled")||strings.Contains(got,"Not attempted"){t.Fatal("invalid handshake report")}
}
