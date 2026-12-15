package mobilesqlite

import (
    "context"
    "crypto/rand"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "net/url"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "time"

    "github.com/gorilla/websocket"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

var lost=errors.New("TRANSPORT_LOST")
var changed=errors.New("TARGET_CHANGED")
var denied=errors.New("ACCESS_DENIED")
var protocol=errors.New("PROTOCOL_ERROR")
var waiting=errors.New("BRIDGE_DISCOVERY_TIMEOUT")

func remoteError(code string)error{
    switch code{
    case "":return nil
    case "TARGET_CHANGED":return changed
    case "ACCESS_DENIED":return denied
    case "SQL_EXECUTOR_UNAVAILABLE","BRIDGE_EXECUTION_FAILED","SQLITE_CANTOPEN","SQLITE_IOERR","SQLITE_CORRUPT","SQL_NOT_ALLOWED","SQLITE_ERROR","SQLITE_BUSY","SQLITE_LOCKED","QUERY_CANCELLED",
        "RESULT_TOO_LARGE","SNAPSHOT_TOO_LARGE","SESSION_EXPIRED","ENCRYPTED_DB_UNSUPPORTED","READ_ONLY":
        return errors.New(code)
    default:return protocol
    }
}

// The launcher's owner-only socket transports the VM URI once per connection.
// The device manifest generation is verified by the chosen isolate at open.
func relay(device,app string)(string,error){
    dir:=fmt.Sprintf("/private/tmp/janus-vm-%d",os.Getuid())
    key:=sha256.Sum256([]byte(device+"\x00"+app))
    path:=filepath.Join(dir,hex.EncodeToString(key[:12]))
    for _,p:=range []string{dir,path}{
        st,err:=os.Lstat(p);if os.IsNotExist(err){return "",nil}
        if err!=nil||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid())||st.Mode().Perm()&0077!=0||
            p==dir&&!st.IsDir()||p==path&&st.Mode()&os.ModeSocket==0{return "",denied}
    }
    c,err:=net.DialTimeout("unix",path,time.Second);if err!=nil{return "",lost}
    defer c.Close();c.SetReadDeadline(time.Now().Add(time.Second))
    raw,err:=io.ReadAll(io.LimitReader(c,4096));if err!=nil||len(raw)==4096{return "",protocol}
    if len(raw)==0{return "",waiting}
    u,err:=url.Parse(string(raw))
    if err!=nil||u.Scheme!="ws"||u.User!=nil||u.Port()==""||u.Hostname()!="127.0.0.1"&&u.Hostname()!="::1"||!strings.HasSuffix(u.Path,"/ws"){return "",protocol}
    return u.String(),nil
}

type bridge struct{
    ws *websocket.Conn
    isolate,app,generation,id,session string
    seq int
}

func (b *bridge) rpc(ctx context.Context,method string,params map[string]string,dst any)error{
    b.seq++
    deadline,ok:=ctx.Deadline();if !ok{deadline=time.Now().Add(10*time.Second)}
    b.ws.SetWriteDeadline(deadline);b.ws.SetReadDeadline(deadline)
    stop:=context.AfterFunc(ctx,func(){b.ws.Close()});defer stop()
    if err:=b.ws.WriteJSON(map[string]any{"jsonrpc":"2.0","id":b.seq,"method":method,"params":params});err!=nil{return lost}
    var response struct{ID int;Result json.RawMessage;Error json.RawMessage}
    if b.ws.ReadJSON(&response)!=nil{return lost}
    if response.ID!=b.seq||len(response.Error)!=0||json.Unmarshal(response.Result,dst)!=nil{return protocol}
    return nil
}

func openBridge(ctx context.Context,uri,app,generation,id string)(*bridge,error){
    dialer:=websocket.Dialer{HandshakeTimeout:3*time.Second}
    ws,_,err:=dialer.DialContext(ctx,uri,nil);if err!=nil{return nil,lost}
    ws.SetReadLimit(4<<20)
    b:=&bridge{ws:ws,app:app,generation:generation,id:id}
    defer func(){if b.session==""{ws.Close()}}()
    var vm struct{Isolates []struct{ID string}}
    if err=b.rpc(ctx,"getVM",map[string]string{},&vm);err!=nil{return nil,err}
    if len(vm.Isolates)>64{return nil,protocol}
    for _,iso:=range vm.Isolates{
        var info struct{ExtensionRPCs []string}
        if err=b.rpc(ctx,"getIsolate",map[string]string{"isolateId":iso.ID},&info);err!=nil{return nil,err}
        for _,name:=range info.ExtensionRPCs{
            if name=="ext.janus.sqlite.rpc"{
                if b.isolate!=""{return nil,errors.New("AMBIGUOUS_TARGET")}
                b.isolate=iso.ID
            }
        }
    }
    if b.isolate==""{return nil,errors.New("BRIDGE_UNAVAILABLE")}
    b.seq=0
    if _,err=b.call(ctx,"open","");err!=nil{return nil,err}
    if b.session==""{return nil,protocol}
    return b,nil
}

func (b *bridge) call(ctx context.Context,op,sql string)(engine.Result,error){
    var reply struct{Nonce,Session,Error string;Result engine.Result}
    var salt [24]byte
    if _,err:=rand.Read(salt[:]);err!=nil{return engine.Result{},err}
    nonce:=hex.EncodeToString(salt[:])
    params:=map[string]string{"isolateId":b.isolate,"nonce":nonce,"app":b.app,"generation":b.generation,
        "id":b.id,"session":b.session,"seq":strconv.Itoa(b.seq),"op":op,"sql":sql}
    if err:=b.rpc(ctx,"ext.janus.sqlite.rpc",params,&reply);err!=nil{return engine.Result{},err}
    if reply.Nonce!=nonce{return engine.Result{},protocol}
    if err:=remoteError(reply.Error);err!=nil{return engine.Result{},err}
    if op=="open"{b.session=reply.Session}
    return reply.Result,nil
}

func (b *bridge) close(){
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
    b.call(ctx,"close","");b.ws.Close()
}
