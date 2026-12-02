package website

import (
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "syscall"
    "time"

    "golang.org/x/sys/unix"

    "github.com/leo1394/homebrew-janus/internal/store"
)

// Audit records contain fixed event names and opaque IDs, never URLs, user
// names, form values, permits, errors from websites, or credential material.
func(h *Host)audit(event,account,session string)error{
    h.auditMu.Lock();defer h.auditMu.Unlock()
    dir:=filepath.Join(h.Store.Root,"website","audit");if err:=store.SecureDir(dir);err!=nil{return err}
    if h.auditID==""{h.auditID=token()}
    fd,err:=syscall.Open(filepath.Join(dir,h.auditID+".jsonl"),syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|unix.O_CLOEXEC,0600);if err!=nil{return errors.New("website audit unavailable")}
    f:=os.NewFile(uintptr(fd),"website-audit");defer f.Close();info,err:=f.Stat();if err!=nil{return errors.New("website audit unavailable")}
    st,ok:=info.Sys().(*syscall.Stat_t);if !ok||st.Uid!=uint32(os.Getuid())||!info.Mode().IsRegular()||info.Mode().Perm()!=0600||info.Size()>8<<20{return errors.New("unsafe or full website audit file")}
    return json.NewEncoder(f).Encode(struct{Time string `json:"time"`;Event string `json:"event"`;Account string `json:"accountId"`;Session string `json:"sessionId"`}{h.Now().UTC().Format(time.RFC3339Nano),event,account,session})
}
