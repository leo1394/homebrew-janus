package approval

import (
    "bytes"
    "crypto/aes"
    "crypto/cipher"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "unicode"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
)

// A route binds the endpoint, host pin and phone identity. A missing or
// unreadable preview key must never prevent approval or a generic alert.
func(g *Gate)loadPreview(dir string){
    if dir==""||g.route==""{return}
    g.previewPath=filepath.Join(dir,"preview-"+g.route)
    info,err:=os.Lstat(g.previewPath)
    if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()!=32{return}
    if key,err:=os.ReadFile(g.previewPath);err==nil&&len(key)==32{g.previewKey=key}
}

// Called under Gate.mu after phone verification. The response is protected
// by pinned TLS or the end-to-end encrypted relay reply, never the gateway.
func(g *Gate)offerPreview(w http.ResponseWriter,r *http.Request){
    if r.Header.Get("X-Janus-Preview")!="v1"||g.previewPath==""{return}
    if g.previewKey==nil{
        key:=make([]byte,32)
        rand.Read(key)
        f,err:=os.OpenFile(g.previewPath,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
        if err!=nil{return}
        _,err=f.Write(key)
        if f.Close()!=nil||err!=nil{os.Remove(g.previewPath);return}
        g.previewKey=key
    }
    w.Header().Set("X-Janus-Preview-Key",base64.StdEncoding.EncodeToString(g.previewKey))
}

type preview struct{
    Host,Device,Kind,Database,Mode string
    Threshold,Voters int
    Expires int64
}

func previewLabel(value string)string{
    var b strings.Builder
    for _,r:=range value{
        if b.Len()>=96{break}
        if unicode.IsLetter(r)||unicode.IsDigit(r)||strings.ContainsRune(" ._-()",r){b.WriteRune(r)}
    }
    return strings.TrimSpace(b.String())
}

func(g *Gate)sealPreview(raw []byte)string{
    if len(g.previewKey)!=32||len(g.route)!=32{return ""}
    var t struct{
        Ticket
        Mode string
        Threshold,Voters int
    }
    if json.Unmarshal(raw,&t)!=nil{return ""}
    p:=preview{Host:previewLabel(t.Host),Device:previewLabel(t.Device),Expires:t.Expires}
    if p.Host==""||p.Device==""{return ""}
    switch t.Scope{
    case api.ReadScope,"允许本机 Agent 只读访问，写入需另行授权":p.Kind="mysql"
    case "允许本机 Agent 只读访问当前 PostgreSQL 数据库":p.Kind="postgresql"
    case "允许完整 SSH 交互终端访问":p.Kind="ssh"
    case "允许建立 Agent SSH 传输，应用身份验证仍须单独完成":p.Kind="agent"
    default:return ""
    }
    if p.Kind=="mysql"||p.Kind=="postgresql"{p.Database=previewLabel(t.Database)}
    switch t.Mode{
    case "remote","both","either":p.Mode=t.Mode
    case "quorum":
        if t.Threshold>0&&t.Threshold<=t.Voters{p.Mode,p.Threshold,p.Voters=t.Mode,t.Threshold,t.Voters}
    }
    data,err:=json.Marshal(p)
    if err!=nil||len(data)>768{return ""}
    // Fixed-length ciphertext hides label lengths and request type.
    plain:=append(data,bytes.Repeat([]byte(" "),768-len(data))...)
    block,err:=aes.NewCipher(g.previewKey)
    if err!=nil{return ""}
    aead,err:=cipher.NewGCMWithRandomNonce(block)
    if err!=nil{return ""}
    box:=aead.Seal(nil,nil,plain,[]byte("janus-preview-v1|"+g.route))
    return base64.StdEncoding.EncodeToString(box)
}
