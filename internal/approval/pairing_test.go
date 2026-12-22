package approval

import (
    "bufio"
    "bytes"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net"
    "net/http/httptest"
    "strings"
    "testing"
    "time"
)

func TestHostPlatform(t *testing.T){
    for _,c:=range [][3]string{
        {"linux","ID=\"ubuntu\"\n","ubuntu"},{"linux","ID=debian\nID_LIKE=ubuntu","linux"},
        {"linux","ID=openharmony","harmonyos"},{"linux","","linux"},
        {"darwin","","macos"},{"windows","","windows"},
    }{
        if hostPlatform(c[0],c[1])!=c[2]{t.Fatal(c)}
    }
}

func TestPairing(t *testing.T){
    root:=t.TempDir()
    phone,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    other,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    newHost:=func(dir,address string,configured []byte)*Hub{
        h,err:=NewHub(dir,"Builder",address,"unused",[]byte("fixture"),configured)
        if err!=nil{t.Fatal(err)}
        return h
    }
    h:=newHost(root,"builder.test:28443",nil)
    if h.Gate()!=nil{t.Fatal("unpaired access")}
    call:=func(invite string,k *ecdsa.PrivateKey,tamper bool)int{
        raw,_:=k.PublicKey.Bytes()
        pub:=base64.StdEncoding.EncodeToString(raw)
        token:=strings.Repeat("ef",32)
        sum:=sha256.Sum256([]byte("janus-pair-v1|"+invite+"|"+pub+"|"+token))
        sig,_:=ecdsa.SignASN1(rand.Reader,k,sum[:])
        if tamper{token=""}
        body,_:=json.Marshal(map[string]string{"Phone":pub,"Device":token,"Invite":invite,"Signature":base64.StdEncoding.EncodeToString(sig)})
        w:=httptest.NewRecorder()
        h.ServeHTTP(w,httptest.NewRequest("POST","/v1/pair",bytes.NewReader(body)))
        if (w.Code==200)!=(w.Header().Get("X-Janus-Platform")!=""){t.Fatal("unexpected platform disclosure")}
        return w.Code
    }
    old:=h.begin()
    old.expires=time.Now().Add(-time.Second)
    if call(old.value,phone,false)!=409||h.Gate()!=nil{t.Fatal("accepted expired invitation")}
    h.end(old)
    active:=h.begin()
    if h.begin()!=nil||call(old.value,phone,false)!=409||call(active.value,phone,true)!=403{t.Fatal("overlap or tampering")}
    if call(active.value,phone,false)!=200||call(active.value,phone,false)!=409{t.Fatal("one-time use")}
    route:=h.Gate().route
    h=newHost(root,"builder.test:28443",nil)
    if h.Gate().route!=route||h.Gate().push.token!=strings.Repeat("ef",32){t.Fatal("restart lost pairing")}
    original:=h.Gate()
    again:=h.begin()
    if call(again.value,other,false)!=403||call(again.value,phone,false)!=200||h.Gate()!=original{t.Fatal("replacement or active lease disruption")}
    moved:=func(id string)*Hub{
        moved:=newHost(root,"builder.test:29443",nil)
        if err:=moved.RequirePairing(id,"builder.test:28443");err!=nil{t.Fatal(err)}
        return moved
    }
    h=moved("first")
    if !h.NeedsPairing()||h.Gate()!=nil{t.Fatal("old pairing active after address change")}
    w:=httptest.NewRecorder()
    h.ServeHTTP(w,httptest.NewRequest("POST","/v1/approval",nil))
    if w.Code!=403{t.Fatal("old private access allowed")}
    h=moved("first")
    if h.Gate()!=nil{t.Fatal("restart skipped pairing")}
    scan:=h.begin()
    if !strings.HasPrefix(scan.value,"janus://pair/builder.test:29443/")||call(again.value,phone,false)!=409{t.Fatal("incorrect new invitation")}
    if call(scan.value,other,false)!=403||h.Gate()!=nil{t.Fatal("replacement phone allowed")}
    if call(scan.value,phone,false)!=200||h.Gate()==nil||h.Gate().route==route{t.Fatal("rescan failed")}
    h=moved("first")
    if h.NeedsPairing()||h.Gate()==nil{t.Fatal("restart did not retain new pairing")}
    h=moved("second")
    if h.Gate()!=nil{t.Fatal("different generation accepted")}
    configured,_:=other.PublicKey.Bytes()
    if _,err:=NewHub(root,"test","test:123","",[]byte("fixture"),configured);err==nil{t.Fatal("conflict")}
    trusted,_:=phone.PublicKey.Bytes()
    h=newHost(t.TempDir(),"second.test:28443",trusted)
    if h.Gate().route==route||call(h.begin().value,other,false)!=403{t.Fatal("host isolation")}
}

func TestPairingTerminalDisconnect(t *testing.T){
    h,_:=NewHub(t.TempDir(),"server","test:123","",[]byte("fixture"),nil)
    client,server:=net.Pipe()
    done:=make(chan struct{})
    go func(){h.PairTerminal(server);close(done)}()
    client.SetDeadline(time.Now().Add(2*time.Second))
    fmt.Fprintln(client,"PAIR")
    line,err:=bufio.NewReader(client).ReadString('\n')
    if err!=nil||!strings.HasPrefix(line,"janus://pair/test:123/"){t.Fatal("no invitation")}
    client.Close()
    select{case <-done:case <-time.After(2*time.Second):t.Fatal("terminal still open")}
    if h.pending!=nil{t.Fatal("stale invite")}
}
