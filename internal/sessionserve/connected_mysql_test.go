package sessionserve

import (
    "context"
    "encoding/json"
    "net"
    "os"
    "path/filepath"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func TestReadBackendRequiresExistingConnectionWithoutNativeFallback(t *testing.T){
    s:=store.Store{Root:t.TempDir()};p:=janus.Profile{ID:"database:fixture",Platform:"database",Type:"mysql"}
    _,err:=productionBackend(s)(context.Background(),store.Account{},p,"",leaseRequest{Scope:scope{Access:"read"}},time.Minute)
    if err==nil||err.Error()!="mysql_connection_required"{t.Fatal("missing connection attempted native approval",err)}
}
func TestReadBackendUsesOwnerProtocolAndRejectsOldOwner(t *testing.T){
    for _,version:=range []int{0,1}{t.Run(string(rune('0'+version)),func(t *testing.T){
        dir,err:=os.MkdirTemp("/private/tmp","jsreuse-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
        s:=store.Store{Root:dir};if err=os.Mkdir(filepath.Join(dir,"mysql"),0700);err!=nil{t.Fatal(err)}
        path:=filepath.Join(dir,"mysql","owner.sock");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close();if err=os.Chmod(path,0600);err!=nil{t.Fatal(err)}
        p:=janus.Profile{ID:"database:fixture",Platform:"database",Type:"mysql"};requests:=make(chan string,20);done:=make(chan struct{})
        go func(){defer close(done);for{c,e:=listener.Accept();if e!=nil{return};go func(){defer c.Close();decoder:=json.NewDecoder(c);encoder:=json.NewEncoder(c);for{var q database.Request;if decoder.Decode(&q)!=nil{return};requests<-q.Method;r:=database.Response{ID:q.ID,DeviceID:p.ID,Binding:database.Binding(p),Accepting:true,ReadAccessVersion:version};switch q.Method{case "read-open":r.Session=&database.SessionInfo{ID:"read-child"};case "read":r.ReadResult=&database.ReadResult{RowCount:1};case "status":default:r.Error="unexpected_method"};if encoder.Encode(r)!=nil{return}}}()}}()
        b,err:=productionBackend(s)(context.Background(),store.Account{},p,"",leaseRequest{Scope:scope{Access:"read"}},time.Minute)
        if version==0{if err==nil||err.Error()!="mysql_owner_upgrade_required"{t.Fatal("old owner not rejected",err)}}else{
            if err!=nil{t.Fatal(err)};r,err:=b.Execute(context.Background(),execution{Operation:"sql.query",SQL:"SELECT 1",MaxRows:10,Timeout:1000});b.Close();if err!=nil||r.RowCount!=1{t.Fatal("owner read not used",err)}
        }
        listener.Close();<-done
        closeCount:=len(requests);for i:=0;i<closeCount;i++{method:=<-requests;if method=="open"||method=="query"{t.Fatal("unrestricted owner method used")}}
    })}
}
