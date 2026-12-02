package ssh

import (
    "context"
    "net"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)
func TestControlPathBudgetBytesAndTemporarySuffix(t *testing.T){
    if !controlPathFits(strings.Repeat("x",85))||controlPathFits(strings.Repeat("x",86))||controlPathFits(strings.Repeat("界",29)){t.Fatal("wrong sockaddr byte budget")}
}
func TestLongControlPathIsolationAndCreation(t *testing.T){
    r,p:=fixture(t)
    root:=filepath.Join(r.Store.Root,strings.Repeat("long",30));s:=store.Store{Root:root};saved,_,err:=s.Add(p.User,p.Host,p.Port);if err!=nil{t.Fatal(err)}
    r.Store=s;p=saved
    original:=r.path(p);if !controlPathFits(original)||original==r.legacyPath(p){t.Fatal("missing short fallback")}
    q:=*r;q.CredentialNamespace="another";if q.path(p)==original{t.Fatal("namespace collision")}
    q=*r;q.Store.Root=filepath.Join(root,"other");if q.path(p)==original{t.Fatal("registry collision")}
    for _,mutate:=range []func(){func(){p.Port++},func(){p.CredentialSlot=strings.Repeat("a",64)},func(){p.User="bob"}}{mutate();if r.path(p)==original{t.Fatal("target or credential collision")}}
    p=saved
    r.Run=func(_ context.Context,args,env []string,terminal bool)error{
        if strings.Contains(strings.Join(args," "),"-M -N -f"){
            // Exercise the longest reserved temporary publication name too.
            l,e:=net.Listen("unix",original+".12345678901234567");if e!=nil{t.Fatal(e)};l.Close()
            socket(t,r,p)
        };return nil
    }
    if err:=r.Ensure(context.Background(),p);err!=nil{t.Fatal(err)}
    if r.path(p)!=original{t.Fatal("unstable path after listener creation")}
}
func TestShortDirectoryRejectsLinksAndPublicMode(t *testing.T){
    root,err:=os.MkdirTemp("/private/tmp","jcs-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    // The fixed ancestor check also refuses caller-owned roots beneath this one.
    public:=filepath.Join(root,"public");os.Mkdir(public,0755)
    if err:=store.SecureDir(public);err==nil{t.Fatal("public directory accepted")}
    link:=filepath.Join(root,"link");os.Symlink(public,link)
    if err:=store.SecureDir(link);err==nil{t.Fatal("symlink accepted")}
    if err:=secureShortControlDirectory(link,true);err==nil{t.Fatal("untrusted short ancestor accepted")}
}
func TestLegacySocketPreservedAboveCreationBudget(t *testing.T){
    r,p:=fixture(t)
    // Exactly 90-byte published path fits Darwin, but cannot safely create the
    // OpenSSH temporary suffix. Preserve an already-running old master.
    suffix:=len(filepath.Join("ssh",filepath.Base(r.legacyPath(p))))+1
    root:=r.Store.Root+strings.Repeat("x",90-suffix-len(r.Store.Root))
    defer os.RemoveAll(root)
    r.Store=store.Store{Root:root};if err:=store.SecureDir(filepath.Join(root,"ssh"));err!=nil{t.Fatal(err)}
    l,err:=net.Listen("unix",r.legacyPath(p));if err!=nil{t.Fatal(err)};defer l.Close()
    if r.path(p)!=r.legacyPath(p){t.Fatal("live legacy listener migrated")}
    r.Run=func(context.Context,[]string,[]string,bool)error{return nil}
    if live,err:=r.Connected(context.Background(),p);err!=nil||!live{t.Fatal(live,err)}
}
