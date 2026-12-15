package mobilesqlite

import (
    "context"
    "errors"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/mobile"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestRouteMatrix(t *testing.T){
    file:=engine.Candidate{ID:"db",Name:"db.sqlite",Identity:"generation"}
    all:=Entry{Candidate:file,Live:true,native:&file}
    backup:=Entry{Candidate:engine.Candidate{Digest:"hash"}}
    for _,tc:=range []struct{mode,uri string;entry Entry;want string}{
        {"auto","vm",all,"flutter"},{"live","vm",all,"flutter"},
        {"snapshot","vm",all,"snapshot"},{"auto","",all,"android"},
        {"live","",backup,""},{"auto","",backup,"snapshot"},
        {"auto","vm",Entry{},""},
    }{
        s:=&Session{Target:Target{Mode:tc.mode},uri:tc.uri}
        if got:=s.Route(tc.entry);got!=tc.want{t.Fatalf("%s got %q want %q",tc.mode,got,tc.want)}
    }
    s:=&Session{Target:Target{Provider:"android"},Active:all,generation:"g"}
    if s.WriteAllowed(){t.Fatal("implicit write grant")}
    s.Active.NativeWrite=true
    if !s.WriteAllowed(){t.Fatal("no explicit write capability")}
    s.Locked=true
    if s.WriteAllowed(){t.Fatal("overrode locked session")}
    s.Locked=false;s.Provider="snapshot"
    if s.WriteAllowed(){t.Fatal("writable snapshot")}
}

func TestRegistryRevocationAndIsolation(t *testing.T){
    st:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    a:=Target{App:"dev.janus.demo",Mobile:"phone1",Name:"a.db",Database:"db",Identity:"g1",User:"0",Platform:"android"}
    b:=a;b.Mobile="phone2"
    if err:=Save(st,&a);err!=nil{t.Fatal(err)}
    if err:=Save(st,&b);err!=nil{t.Fatal(err)}
    if a.ID==b.ID{t.Fatal("phone identity not bound")}
    file:=filepath.Join(st.Root,"sqlite","targets.json")
    info,err:=os.Stat(file);if err!=nil||info.Mode().Perm()!=0600{t.Fatal("insecure registry")}
    if err=Revoke(st,a.ID,false);err!=nil{t.Fatal(err)}
    if Save(st,&a)!=changed{t.Fatal("stale session revived")}
    if err=Revoke(st,a.ID,true);err!=nil{t.Fatal(err)}
    if Save(st,&a)!=changed{t.Fatal("resurrected removed registration")}
    if row,err:=Get(st,b.ID);err!=nil||row.Mobile!="phone2"{t.Fatal("unrelated device changed")}
    if err=os.Rename(file,file+".old");err!=nil{t.Fatal(err)}
    if err=os.Symlink(file+".old",file);err!=nil{t.Fatal(err)}
    if _,err=List(st);err==nil{t.Fatal("followed registry symlink")}
}

func TestDiscoveryDoesNotBypassDenial(t *testing.T){
    calls:=0
    r:=&mobile.Runtime{Run:func(ctx context.Context,path string,args ...string)([]byte,error){
        calls++
        cmd:=strings.Join(args," ")
        switch{
        case strings.Contains(cmd,"getprop"):return []byte("serial"),nil
        case strings.Contains(cmd,"get-current-user"):return []byte("0"),nil
        default:return nil,errors.New("denied")
        }
    }}
    s:=&Session{runtime:r,device:mobile.Device{ID:"serial"},Target:Target{Platform:"android",User:"0"}}
    if err:=s.Discover(context.Background(),"dev.janus.test","auto","db");err==nil||calls!=3{t.Fatalf("unexpected fallback, %d calls",calls)}
    if err:=s.Discover(context.Background(),"dev.bad;command","auto","db");err!=denied||calls!=3{t.Fatal("unsafe app identifier accepted")}
}

func TestSnapshotCleanupPreservesActive(t *testing.T){
    root:=filepath.Join(t.TempDir(),"base")
    a,err:=tempCopy(root);if err!=nil{t.Fatal(err)}
    defer a.close()
    b,err:=tempCopy(root);if err!=nil{t.Fatal(err)}
    if _,err=os.Stat(a.dir);err!=nil{t.Fatal("deleted active snapshot")}
    b.lock.Close()
    c,err:=tempCopy(root);if err!=nil{t.Fatal(err)};defer c.close()
    if _,err=os.Stat(b.dir);!os.IsNotExist(err){t.Fatal("did not recover stale snapshot")}
}
