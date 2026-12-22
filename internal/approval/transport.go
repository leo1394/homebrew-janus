package approval

import (
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "net/http"
)

type Transport = api.Transport
const (
    Private = api.Private
    Dual = api.Dual
    RelayOnly = api.RelayOnly
)
func TransportPolicy(configured,origin string)(Transport,error){return api.TransportPolicy(configured,origin)}

// ConfigureTransport runs once, before any listener is started. The private
// policy never opens an uplink, even if the previous origin is still present.
func(h *Hub)ConfigureTransport(mode Transport,origin,node string,local bool)error{
    if mode!=Private&&mode!=Dual&&mode!=RelayOnly{return denied}
    if h.transport!=nil||h.mode!=""{return denied}
    h.mode=mode
    if mode==Private{return nil}
    if origin==""{return denied}
    return h.StartRelay(origin,node,local)
}

func(h *Hub)privateHTTP(w http.ResponseWriter,r *http.Request){
    if h.mode==RelayOnly{w.WriteHeader(http.StatusForbidden);return}
    if r.Method==http.MethodHead&&r.URL.Path=="/v1/approval/transport"{
        // No credentials or ticket data. Only a pinned TLS client may rely
        // on this response to choose its route before submitting a proof.
        mode:=Private
        if h.transport!=nil{mode=Dual}
        w.Header().Set("Cache-Control","no-store")
        w.Header().Set("X-Janus-Transport",string(mode))
        w.WriteHeader(http.StatusNoContent)
        return
    }
    h.serve(w,r,"")
}
