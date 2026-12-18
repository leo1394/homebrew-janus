// Package sessionserve dispatches connection-bound native leases by resource type.
package sessionserve

import (
    "bufio"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "io"
    "time"

    "github.com/leo1394/homebrew-janus/internal/cliprovider"
    "github.com/leo1394/homebrew-janus/internal/store"
)

type envelope struct{Version int `json:"version"`;ID string `json:"requestID"`;Method string `json:"method"`;Parameters json.RawMessage `json:"parameters"`}
func decode(data []byte,out any)error{d:=json.NewDecoder(bytes.NewReader(data));d.DisallowUnknownFields();d.UseNumber();if err:=d.Decode(out);err!=nil{return errors.New("invalid_request")};var extra any;if d.Decode(&extra)!=io.EOF{return errors.New("invalid_request")};return nil}
// devices --json publishes UUIDs without the registry namespace.
func databaseResourceID(id string)string{
    if len(id)==36{return "database:"+id}
    return id
}
func Serve(ctx context.Context,s store.Store,namespace string,input io.Reader,output io.Writer,idle time.Duration)error{
    if idle<5*time.Minute||idle>time.Hour{return errors.New("invalid idle timeout")}
    reader:=bufio.NewReaderSize(input,65536)
    first,err:=reader.ReadSlice('\n');if err==io.EOF&&len(first)==0{return nil};if err!=nil{return errors.New("invalid_request")}
    var q envelope;if decode(first,&q)!=nil||q.Version!=1||q.ID==""||len(q.ID)>128{return errors.New("invalid_request")}
    // Route only by a saved device, never a caller-supplied host/password.
    var hint struct{Resource string `json:"resourceID"`};_ = json.Unmarshal(q.Parameters,&hint)
    p,lookup:=s.Get(databaseResourceID(hint.Resource))
    if q.Method=="session.request"&&lookup==nil&&p.IsNetworkDatabase(){return serveDatabase(p.Type,ctx,s,namespace,io.MultiReader(bytes.NewReader(first),reader),output,idle,productionBackend(s))}
    return cliprovider.ServeWithIdleTimeout(ctx,s,namespace,io.MultiReader(bytes.NewReader(first),reader),output,idle)
}
