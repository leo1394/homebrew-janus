package relay

import (
    "bytes"
    "context"
    "crypto/ed25519"
    "encoding/json"
    "net/http"
    "time"
)

func noRedirect(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}

var notificationClient=&http.Client{Timeout:5*time.Second,CheckRedirect:noRedirect}

func PostNotice(ctx context.Context,origin,action,ref string,key ed25519.PrivateKey,expires int64)error{
    n:=Notice{Node:key.Public().(ed25519.PublicKey),Ref:ref,Time:expires}
    n.Signature=ed25519.Sign(key,n.Message(origin,action))
    raw,_:=json.Marshal(n)
    req,err:=http.NewRequestWithContext(ctx,"POST",origin+"/v3/"+action,bytes.NewReader(raw))
    if err!=nil{return err}
    req.Header.Set("Content-Type","application/json")
    res,err:=notificationClient.Do(req)
    if err!=nil{return invalid}
    defer res.Body.Close()
    if res.StatusCode!=204{return invalid}
    return nil
}
