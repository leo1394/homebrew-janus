package mobilesqlite

import (
    "crypto/sha256"
    "fmt"
    "os"
    "path/filepath"
    "testing"
)

func TestWorkerVerification(t *testing.T){
    p:=filepath.Join(t.TempDir(),"worker")
    digest:=fmt.Sprintf("%x",sha256.Sum256([]byte("sample")))
    if _,e:=readWorker(p,digest);e==nil{t.Fatal("missing worker")}
    if e:=os.WriteFile(p,[]byte("sample"),0600);e!=nil{t.Fatal(e)}
    if _,e:=readWorker(p,digest);e!=nil{t.Fatal(e)}
    if _,e:=readWorker(p,"");e==nil{t.Fatal("missing signed digest")}
    if e:=os.Symlink(p,p+".link");e!=nil{t.Fatal(e)}
    if _,e:=readWorker(p+".link",digest);e==nil{t.Fatal("followed link")}
    if e:=os.WriteFile(p,[]byte("modified"),0600);e!=nil{t.Fatal(e)}
    if _,e:=readWorker(p,digest);e==nil{t.Fatal("tampered worker")}
}
