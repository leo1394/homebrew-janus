package website

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "net"
    "os"
    "path/filepath"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
)

// Only session metadata and revocation are exposed to local clients. Password
// delivery remains confined to the browser's Native Messaging connection.
func(h *Host)Control(ctx context.Context)(func(),error){
    dir:=filepath.Join(h.Store.Root,"website");if err:=store.SecureDir(dir);err!=nil{return nil,err}
    path:=filepath.Join(dir,token()[:16]+".sock")
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{return nil,err}
    if err:=os.Chmod(path,0600);err!=nil{listener.Close();return nil,err}
    go func(){for{conn,err:=listener.AcceptUnix();if err!=nil{return};go func(){defer conn.Close();if !sameUser(conn){return};conn.SetDeadline(time.Now().Add(5*time.Second));scanner:=bufio.NewScanner(conn);scanner.Buffer(make([]byte,1024),4096);for scanner.Scan(){var q database.Request;if json.Unmarshal(scanner.Bytes(),&q)!=nil{return};r:=database.Response{ID:q.ID,Accepting:true}
        switch q.Method{case "list":r.Sessions=h.List();case "close","revoke":if err:=h.Revoke(q.SessionID);err!=nil{r.Error="unknown website authorization"};default:r.Error="unsupported website control action"}
        if json.NewEncoder(conn).Encode(r)!=nil{return}
    }
    }()}}()
    return func(){listener.Close();os.Remove(path)},nil
}
func sameUser(conn *net.UnixConn)bool{raw,err:=conn.SyscallConn();if err!=nil{return false};var uid uint32;var peerErr error;err=raw.Control(func(fd uintptr){uid,peerErr=socketPeerUID(int(fd))});return err==nil&&peerErr==nil&&uid==uint32(os.Getuid())}
func CheckExtensionOrigin(origin,id string)error{if len(id)!=32{return errors.New("invalid extension ID")};for _,c:=range id{if c<'a'||c>'p'{return errors.New("invalid extension ID")}};if origin!="chrome-extension://"+id+"/"{return errors.New("extension origin is not allowed")};return nil}
