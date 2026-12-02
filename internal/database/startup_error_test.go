package database

import (
    "bytes"
    "errors"
    "strings"
    "testing"
)
func TestStartupDiagnosticRoundtripAndSafeFallback(t *testing.T){
    target:=Target{Host:"db.example",Port:3307,User:"fixture"}
    var wire bytes.Buffer
    if err:=WriteStartupFailure(&wire,&ConnectionError{Code:"tls_unsupported",Target:target});err!=nil{t.Fatal(err)}
    if strings.Contains(wire.String(),"fixture")||strings.Contains(wire.String(),"db.example"){t.Fatal("child transmitted unnecessary identity")}
    var failure *StartupError
    if !errors.As(parseStartupFailure(wire.String(),target,true),&failure)||failure.Diagnostic.Code!="tls_unsupported"||failure.Diagnostic.Target!=target||!failure.Pending{t.Fatal("diagnostic lost")}
    wire.Reset();if err:=WriteStartupFailure(&wire,errors.New("private arbitrary error"));err!=nil{t.Fatal(err)}
    if strings.Contains(wire.String(),"private"){t.Fatal("unclassified internal diagnostic escaped")}
    for _,bad:=range []string{"",`{"startupError":"unknown","message":"private"}`,`{"startupError":"connection_failed","message":"bad\u001b"}`}{
        e:=parseStartupFailure(bad,target,false)
        if strings.Contains(e.Error(),"private")||strings.Contains(e.Error(),"\x1b"){t.Fatal("unsafe startup diagnostic")}
    }
}
