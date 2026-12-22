package main

import (
    "encoding/base64"
    "encoding/hex"
    "strings"
    "testing"

    "github.com/skip2/go-qrcode"
)

func TestPairingQR(t *testing.T){
    host:=strings.Repeat("a",28)+".test:28443"
    pin:=strings.Repeat("ab12",16)
    nonce:=strings.Repeat("\xfb\xff\xef",8)
    invite:="janus://pair/"+host+"/"+pin+"/"+base64.RawURLEncoding.EncodeToString([]byte(nonce))
    old,err:=qrcode.New(invite,qrcode.Medium)
    if err!=nil{t.Fatal(err)}
    code,err:=pairingQR(invite)
    if err!=nil{t.Fatal(err)}
    if code.Content!="J1"+strings.ToUpper(host+"/"+pin+hex.EncodeToString([]byte(nonce))){t.Fatal("compact invitation changed")}
    before,after:=len(old.Bitmap()),len(code.Bitmap())
    t.Logf("terminal QR %dx%d -> %dx%d",before,(before+1)/2,after,(after+1)/2)
    if after>45||after>=before{t.Fatal("QR too large")}
    image,err:=inlinePairingQR(code)
    if err!=nil||!strings.HasPrefix(image,"\x1b]1337;File=inline=1;width=32;height=auto;preserveAspectRatio=1;size=")||!strings.HasSuffix(image,"\a\n"){t.Fatal("inline dimensions")}
    _,data,_:=strings.Cut(image,":")
    raw,err:=base64.StdEncoding.DecodeString(strings.TrimSuffix(data,"\a\n"))
    if err!=nil||!strings.HasPrefix(string(raw),"\x89PNG\r\n\x1a\n"){t.Fatal("inline PNG")}
    if _,err:=pairingQR("invalid");err==nil{t.Fatal("invalid invitation")}
}
