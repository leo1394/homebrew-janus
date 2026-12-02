package ssh

import (
    "crypto/sha256"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "runtime"
    "syscall"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)
// OpenSSH appends a dot and random temporary suffix before atomically publishing
// its listener. Reserve 18 bytes, plus the Unix sockaddr trailing NUL.
func controlPathFits(path string)bool{return len([]byte(path))+18+1<=104}
func shortControlRoot()string{
    root:="/tmp";if runtime.GOOS=="darwin"{root="/private/tmp"}
    return filepath.Join(root,fmt.Sprintf("janus-ssh-%d",os.Getuid()))
}
func(r *Runtime)path(p janus.Profile)string{
    legacy:=r.legacyPath(p)
    if controlPathFits(legacy){return legacy}
    // Existing listeners remain at their original path; never unlink/migrate a
    // live channel merely because the creation budget became more conservative.
    if _,err:=os.Lstat(legacy);err==nil||!errors.Is(err,os.ErrNotExist){return legacy}
    root,err:=filepath.Abs(r.Store.Root);if err!=nil{return legacy}
    key:=root+"\x00"+r.CredentialNamespace+"\x00"+filepath.Base(legacy)+"\x00"+store.Target(p)+"\x00"+p.CredentialSlot
    sum:=sha256.Sum256([]byte(key))
    return filepath.Join(shortControlRoot(),fmt.Sprintf("%x.sock",sum[:16]))
}
func(r *Runtime)controlDirectory(p janus.Profile,create bool)error{
    path:=r.path(p);dir:=filepath.Dir(path)
    if dir==filepath.Join(r.Store.Root,"ssh"){return store.SecureDir(dir)}
    if dir!=shortControlRoot(){return errors.New("unexpected SSH control directory")}
    return secureShortControlDirectory(dir,create)
}
func secureShortControlDirectory(dir string,create bool)error{
    // Fixed temporary root must itself be real, root-owned and sticky when
    // writable by others. Never follow a user-supplied TMPDIR or ancestor link.
    parent,err:=os.Lstat(filepath.Dir(dir));if err!=nil{return err}
    st,ok:=parent.Sys().(*syscall.Stat_t)
    if !ok||!parent.IsDir()||parent.Mode()&os.ModeSymlink!=0||st.Uid!=0||(parent.Mode().Perm()&0022!=0&&parent.Mode()&os.ModeSticky==0){return errors.New("unsafe SSH temporary root")}
    if !create{if _,err:=os.Lstat(dir);errors.Is(err,os.ErrNotExist){return nil}}
    return store.SecureDir(dir)
}
