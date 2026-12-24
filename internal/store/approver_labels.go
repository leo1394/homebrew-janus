package store

import (
    "errors"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "unicode"
    "unicode/utf8"

    "golang.org/x/sys/unix"
)

// Local presentation only. Keep labels outside the policy, pairing records
// and device registry. A replacement key must never inherit a phone's name.
var approverID=regexp.MustCompile("^[0-9a-f]{64}$")

func validApproverLabel(label string)bool{
    if label==""||!utf8.ValidString(label)||utf8.RuneCountInString(label)>64||strings.TrimSpace(label)!=label{return false}
    for _,r:=range label{if !unicode.IsPrint(r){return false}}
    return true
}

func(s Store)ApproverLabel(id string)(string,error){
    if !approverID.MatchString(id){return "",errors.New("invalid approver fingerprint")}
    path:=filepath.Join(s.Root,"approver-"+id+".label")
    fd,err:=unix.Open(path,unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW,0)
    if errors.Is(err,os.ErrNotExist){return "",nil}
    if err!=nil{return "",err}
    f:=os.NewFile(uintptr(fd),path);defer f.Close()
    info,err:=f.Stat();if err!=nil{return "",err}
    if !info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return "",errors.New("unsafe approver label file")}
    b,err:=io.ReadAll(io.LimitReader(f,257));if err!=nil{return "",err}
    if !validApproverLabel(string(b)){return "",errors.New("invalid local phone label; use janus approval approvers clear-label "+id[:16])}
    return string(b),nil
}

func(s Store)SetApproverLabel(id,label string)error{
    if !approverID.MatchString(id){return errors.New("invalid approver fingerprint")}
    if label!=""&&!validApproverLabel(label){return errors.New("use a phone label with 1 to 64 printable characters")}
    if err:=SecureDir(s.Root);err!=nil{return err}
    path:=filepath.Join(s.Root,"approver-"+id+".label")
    if label==""{
        err:=os.Remove(path)
        if errors.Is(err,os.ErrNotExist){return nil}
        return err
    }
    tmp,err:=os.CreateTemp(s.Root,".approver-");if err!=nil{return err}
    defer os.Remove(tmp.Name())
    if _,err=tmp.WriteString(label);err==nil{err=tmp.Sync()}
    closeErr:=tmp.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
    return os.Rename(tmp.Name(),path)
}
