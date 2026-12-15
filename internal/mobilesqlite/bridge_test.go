package mobilesqlite

import (
    "context"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"
    "time"

    "github.com/gorilla/websocket"
)

func TestBridgeChecksNonceAndDenial(t *testing.T){
    for _,tc:=range []struct{code string;replay bool;want error}{
        {"ACCESS_DENIED",false,denied},{"",true,protocol},{"text containing a secret",false,protocol},
    }{
        server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
            u:=websocket.Upgrader{}
            conn,err:=u.Upgrade(w,r,nil);if err!=nil{return};defer conn.Close()
            for{
                var req struct{ID int;Method string;Params map[string]string}
                if conn.ReadJSON(&req)!=nil{return}
                var result any
                switch req.Method{
                case "getVM":result=map[string]any{"isolates":[]map[string]string{{"id":"isolate"}}}
                case "getIsolate":result=map[string]any{"extensionRPCs":[]string{"ext.janus.sqlite.rpc"}}
                case "ext.janus.sqlite.rpc":
                    nonce:=req.Params["nonce"];if tc.replay{nonce="previous"}
                    result=map[string]string{"nonce":nonce,"error":tc.code,"session":"test"}
                }
                if conn.WriteJSON(map[string]any{"id":req.ID,"result":result})!=nil{return}
            }
        }))
        ctx,cancel:=context.WithTimeout(context.Background(),time.Second)
        _,err:=openBridge(ctx,"ws"+strings.TrimPrefix(server.URL,"http"),"test.app","gen","inventory")
        cancel();server.Close()
        if err!=tc.want{t.Errorf("unexpected adapter status: %v",err)}
    }
}
