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
