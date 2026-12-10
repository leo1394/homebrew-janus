package cli

import (
    "bytes"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "os/exec"

    "github.com/leo1394/homebrew-janus/internal/database"
)

func sessionKeychain(root,profile,instance,principal string)func(context.Context,string,string)(string,error){
    return func(ctx context.Context,session,token string)(string,error){
        scope,_:=json.Marshal([]string{root,profile,instance,principal,session})
        digest:=sha256.Sum256(scope)
        request,_:=json.Marshal(map[string]string{"account":hex.EncodeToString(digest[:]),"token":token})
        helper,err:=database.HelperPath();if err!=nil{return "",err}
        cmd:=exec.CommandContext(ctx,helper,"--exclusive-recovery");cmd.Stdin=bytes.NewReader(request)
        data,err:=cmd.Output();if err!=nil||len(data)>4096{return "",errors.New("exclusive recovery Keychain operation failed")}
        return string(data),nil
    }
}
