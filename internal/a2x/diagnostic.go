package a2x

import (
    "context"
    "errors"
)

// PublicDiagnostic preserves only protocol identifiers, never provider bodies or credentials.
func PublicDiagnostic(err error) string {
    if errors.Is(err,context.DeadlineExceeded){return "AGENT_TIMEOUT"}
    if errors.Is(err,context.Canceled){return "AGENT_CANCELLED"}
    var remote *rpcError
    if errors.As(err,&remote){
        switch remote.Message {
        case "NATIVE_TURN_FAILED","NATIVE_TURN_PROVIDER_FAILED","NATIVE_TURN_TRANSPORT_FAILED","NATIVE_TURN_PROTOCOL_FAILED","NATIVE_TURN_INCOMPLETE","TOOL_CATALOG_MISMATCH","SESSION_NOT_FOUND","SESSION_OBSERVE_ONLY","CLIENT_DETACHED":return remote.Message
        }
    }
    return "UPSTREAM_TURN_FAILED"
}
