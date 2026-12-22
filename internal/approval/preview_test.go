package approval

import (
    "bytes"
    "crypto/aes"
    "crypto/cipher"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net/http/httptest"
    "os"
    "strings"
    "testing"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

func TestPreviewProvisioning(t *testing.T){
    phone,_:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader)
    public,_:=phone.PublicKey.Bytes()
    dir:=t.TempDir()
    open:=func(endpoint string)*Gate{
        h,err:=NewHub(dir,"Lab",endpoint,"",[]byte("leaf"),public)
        if err!=nil{t.Fatal(err)}
        return h.Gate()
    }
    g:=open("lab:443")
    request:=func(id string,optIn,valid bool)*httptest.ResponseRecorder{
        q:=proof{Action:"list",Time:time.Now().Unix(),Ref:digest([]byte(id))}
        sum:=sha256.Sum256([]byte(fmt.Sprintf("janus-approval-v1|%s|list|%s|%d",g.pin,q.Ref,q.Time)))
        sig,_:=ecdsa.SignASN1(rand.Reader,phone,sum[:])
        if !valid{sig[0]^=1}
        q.Signature=base64.StdEncoding.EncodeToString(sig)
        data,_:=json.Marshal(q)
        r:=httptest.NewRequest("POST","/v1/approval",bytes.NewReader(data))
        if optIn{r.Header.Set("X-Janus-Preview","v1")}
        w:=httptest.NewRecorder()
        g.ServeHTTP(w,r)
        return w
    }
    const header="X-Janus-Preview-Key"
    if request("legacy",false,true).Header().Get(header)!=""||request("bad",true,false).Header().Get(header)!=""||g.previewKey!=nil{t.Fatal("unrequested key")}
    w:=request("current",true,true)
    key,err:=base64.StdEncoding.DecodeString(w.Header().Get(header))
    if err!=nil||w.Code!=204||len(key)!=32||!bytes.Equal(key,g.previewKey){t.Fatal("missing key")}
    if request("current",true,true).Header().Get(header)!=""{t.Fatal("key on replay")}
    if !bytes.Equal(open("lab:443").previewKey,key)||open("other:443").previewKey!=nil{t.Fatal("persistence or route isolation")}
    if err=os.Chmod(g.previewPath,0644);err!=nil||open("lab:443").previewKey!=nil{t.Fatal("unsafe file permissions")}
}

func TestPreviewEnvelope(t *testing.T){
    g:=&Gate{route:strings.Repeat("b",32)}
    raw:=func(scope string)[]byte{
        b,_:=json.Marshal(map[string]any{"Host":"Lab","Device":"测试机","Address":"secret-address","Actor":"secret-user",
            "Database":"demo","Scope":scope,"Challenge":"secret-nonce","Expires":time.Now().Unix()+120,
            "Mode":"quorum","Threshold":2,"Voters":3})
        return b
    }
    if g.sealPreview(raw(api.ReadScope))!=""{t.Fatal("no key should use fixed payload")}
    g.previewKey=make([]byte,32)
    rand.Read(g.previewKey)
    if g.sealPreview(raw("unknown"))!=""{t.Fatal("unexpected scope")}
    block,_:=aes.NewCipher(g.previewKey)
    aead,_:=cipher.NewGCM(block)
    for scope,kind:=range map[string]string{api.ReadScope:"mysql","允许本机 Agent 只读访问当前 PostgreSQL 数据库":"postgresql",
        "允许完整 SSH 交互终端访问":"ssh","允许建立 Agent SSH 传输，应用身份验证仍须单独完成":"agent"}{
        data:=raw(scope)
        encoded:=g.sealPreview(data)
        box,err:=base64.StdEncoding.DecodeString(encoded)
        if err!=nil||len(box)!=796||encoded==g.sealPreview(data){t.Fatal("envelope length or nonce reuse")}
        open:=func(route string)([]byte,error){return aead.Open(nil,box[:12],box[12:],[]byte("janus-preview-v1|"+route))}
        plain,err:=open(g.route)
        var p preview
        if err!=nil||json.Unmarshal(plain,&p)!=nil||p.Kind!=kind||p.Device!="测试机"||p.Threshold!=2||p.Voters!=3||
            bytes.Contains(plain,[]byte("secret"))||(kind=="mysql"||kind=="postgresql")!=(p.Database=="demo"){t.Fatal("preview fields")}
        if _,err=open("wrong");err==nil{t.Fatal("route substitution")}
        box[42]^=1
        if _,err=open(g.route);err==nil{t.Fatal("ciphertext modification")}
    }
}
