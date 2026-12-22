package main

import (
    "encoding/base64"
    "encoding/hex"
    "errors"
    "fmt"
    "io"
    "os"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/metadata"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/skip2/go-qrcode"
)

// Render from stdin only. A pairing capability never appears in argv.
func pluginCommand()bool{
    if len(os.Args)==2&&os.Args[1]=="--plugin-info"{
        fmt.Printf("approval %s %d\n",metadata.Version,api.Protocol)
        return true
    }
    if len(os.Args)!=3||os.Args[1]!="--render"{return false}
    b,err:=io.ReadAll(io.LimitReader(os.Stdin,1025))
    line:="PAIR"
    if len(b)>0&&b[0]=='J'{line="RELY"}
    if err!=nil||!api.ValidPairInvite(line,b){os.Exit(1)}
    code,err:=pairingQR(string(b))
    if err!=nil{os.Exit(1)}
    switch os.Args[2]{
    case "inline":
        image,err:=inlinePairingQR(code)
        if err!=nil{os.Exit(1)}
        if line=="RELY"{image=strings.Replace(image,"width=32;","width=48;",1)}
        fmt.Print(image)
    case "text":fmt.Print("\x1b[97;40m",code.ToSmallString(false),"\x1b[0m")
    default:os.Exit(1)
    }
    return true
}

// Keep the full pin and nonce while using the QR alphanumeric mode.
func pairingQR(invite string)(*qrcode.QRCode,error){
    if strings.HasPrefix(invite,"J2|")||strings.HasPrefix(invite,"J3|"){return qrcode.New(invite,qrcode.Low)}
    parts:=strings.Split(strings.TrimPrefix(invite,"janus://pair/"),"/")
    if len(parts)!=3{return nil,errors.New("invalid invitation")}
    nonce,err:=base64.RawURLEncoding.DecodeString(parts[2])
    if err!=nil||len(nonce)!=24{return nil,errors.New("invalid nonce")}
    return qrcode.New(strings.ToUpper("J1"+parts[0]+"/"+parts[1]+hex.EncodeToString(nonce)),qrcode.Low)
}

func inlinePairingQR(code *qrcode.QRCode)(string,error){
    png,err:=code.PNG(-8)
    if err!=nil{return "",err}
    return fmt.Sprintf("\x1b]1337;File=inline=1;width=32;height=auto;preserveAspectRatio=1;size=%d:%s\a\n",len(png),base64.StdEncoding.EncodeToString(png)),nil
}

