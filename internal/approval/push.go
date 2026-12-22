package approval

import (
    "context"
    "encoding/hex"
    "fmt"
    "log"
    "net/http"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/pushwire"
)

// Accessed under Gate.mu. Preview contents stay encrypted outside the host.
type subscription struct{
    path,token string
    updated int64
    send func(context.Context,string,time.Time,string)
}

func ValidToken(token string)bool{
    if len(token)<32||len(token)>512{return false}
    _,err:=hex.DecodeString(token)
    return err==nil
}

// EnablePush is called before serving requests. Re-pairing or changing the
// pinned certificate requires a fresh signed notification registration.
func(g *Gate)EnablePush(dir,socket string)error{
    s:=&subscription{path:filepath.Join(dir,"push-"+g.keyID+"-"+g.pin)}
    data,err:=os.ReadFile(s.path)
    if err==nil{
        ts,token,ok:=strings.Cut(string(data)," ")
        updated,e:=strconv.ParseInt(ts,10,64)
        if !ok||e!=nil||!ValidToken(token){return denied}
        s.token,s.updated=token,updated
    }else if !os.IsNotExist(err){return err}
    s.send=func(ctx context.Context,token string,deadline time.Time,preview string){
        if !pushwire.Send(ctx,socket,token,g.route,deadline.Unix(),preview)&&ctx.Err()==nil{log.Print("notification not confirmed")}
    }
    g.push=s
    return nil
}

func(g *Gate)subscribe(w http.ResponseWriter,r *http.Request,token string,q proof){
    s:=g.push
    if s==nil{w.WriteHeader(http.StatusServiceUnavailable);return}
    if !ValidToken(token)||digest([]byte(token))!=q.Ref{w.WriteHeader(400);return}
    if q.Time<=s.updated{w.WriteHeader(409);return}
    if s.save(token,q.Time)!=nil{w.WriteHeader(500);return}
    g.offerPreview(w,r)
    w.WriteHeader(204)
}

func(s *subscription)save(token string,ts int64)error{
    f,err:=os.CreateTemp(filepath.Dir(s.path),".push-")
    if err!=nil{return err}
    defer os.Remove(f.Name())
    _,err=fmt.Fprintf(f,"%d %s",ts,token)
    if f.Close()!=nil||err!=nil||os.Rename(f.Name(),s.path)!=nil{return denied}
    s.token,s.updated=token,ts
    return nil
}
