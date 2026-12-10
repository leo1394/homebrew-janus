package a2x

import (
    "context"
    "errors"
    "fmt"
    "testing"
)

func TestPublicDiagnostic(t *testing.T){
    for _,code:=range []string{"NATIVE_TURN_PROVIDER_FAILED","NATIVE_TURN_TRANSPORT_FAILED","NATIVE_TURN_PROTOCOL_FAILED","NATIVE_TURN_INCOMPLETE"}{
        if got:=PublicDiagnostic(fmt.Errorf("wrapped: %w",&rpcError{Code:-1,Message:code}));got!=code{t.Fatal(got)}
    }
    for _,err:=range []error{errors.New("password=secret"),&rpcError{Code:-1,Message:"provider body token=secret"}}{if PublicDiagnostic(err)!="UPSTREAM_TURN_FAILED"{t.Fatal("unsafe error exposed")}}
    if PublicDiagnostic(context.DeadlineExceeded)!="AGENT_TIMEOUT"{t.Fatal("timeout hidden")}
}
