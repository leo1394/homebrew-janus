//go:build darwin && !janus_no_plugins

// The command plugin implementation for Janus Mobile Devices.
package plugin

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "context"
    "crypto/sha256"
    "debug/macho"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "runtime"
    "syscall"
    "time"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
)

const maxArchive=32<<20
var missing=errors.New("MOBILE_PLUGIN_REQUIRED: run janus plugin install mobile-devices")
var unsupported=errors.New("MOBILE_PLUGIN_UNSUPPORTED: requires macOS arm64 or x86_64")
var invalid=errors.New("MOBILE_PLUGIN_INVALID: verification failed; reinstall with janus plugin install mobile-devices")
var stable=regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var directory=regexp.MustCompile(`^release-[0-9]+$`)

type version struct{
    Version,Arch,Directory,SHA256,WorkerSHA256 string
    Protocol int
}
type state struct{Current,Previous version}

type Manager struct{
    root,dir string
    verify func(string)error
    latest func(context.Context)(asset,error)
}
func New(root string)*Manager{
    return &Manager{root:root,dir:filepath.Join(root,"plugins","mobile"),verify:verifyPublisher,latest:latest}
}
func storeRoot()(string,error){s,e:=store.Default();return s.Root,e}
func supported()bool{return runtime.GOOS=="darwin"&&(runtime.GOARCH=="arm64"||runtime.GOARCH=="amd64")}

func verifyPublisher(path string)error{
    self,err:=os.Executable();if err!=nil{return invalid}
    return verifyMobileSignature(self,path)
}

func verifyMobileSignature(self,path string)error{
    return checkMobileTicket(self,path,true)
}

func checkMobileTicket(self,path string,online bool)error{
    ctx,cancel:=context.WithTimeout(context.Background(),25*time.Second);defer cancel()
    data,err:=exec.CommandContext(ctx,"/usr/bin/codesign","-dv","--verbose=4",self).CombinedOutput()
    team:=regexp.MustCompile(`(?m)^TeamIdentifier=([A-Z0-9]{10})$`).FindSubmatch(data)
    if err!=nil||team==nil{return invalid}
    // An inline codesign requirement starts with "=". Verify the notarized
    // Mach-O directly: app-bundle assessment rejects standalone CLI tools.
    requirement:=`=anchor apple generic and certificate leaf[subject.OU] = "`+string(team[1])+`" and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and identifier "com.janus.ai.confidential.cli.mobile" and notarized`
    // Check cached tickets first so an installed plugin can be used offline.
    // A standalone executable cannot carry a stapled ticket. On a cold host
    // fetch it explicitly, keeping the same publisher and notarization rule.
    if exec.CommandContext(ctx,"/usr/bin/codesign","--verify","--strict","-R",requirement,path).Run()!=nil{
        if !online||exec.CommandContext(ctx,"/usr/bin/codesign","--verify","--strict","--check-notarization","-R",requirement,path).Run()!=nil{return invalid}
    }
    return nil
}

func private(path string)error{
    st,e:=os.Lstat(path);if e!=nil{return e}
    if !st.IsDir()||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return invalid}
    return nil
}

func file(path string,max int64)(*os.File,error){
    f,e:=os.OpenFile(path,os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if e!=nil{return nil,e}
    st,e:=f.Stat()
    if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid())||st.Size()<=0||st.Size()>max{
        f.Close();return nil,invalid
    }
    return f,nil
}

func (m *Manager)read()(state,error){
    for _,p:=range []string{m.root,filepath.Dir(m.dir),m.dir}{
        if err:=private(p);err!=nil{if os.IsNotExist(err){return state{},missing};return state{},invalid}
    }
    f,e:=file(filepath.Join(m.dir,"current.json"),4096)
    if os.IsNotExist(e){return state{},missing};if e!=nil{return state{},invalid};defer f.Close()
    var s state
    data,e:=io.ReadAll(io.LimitReader(f,4097))
    if e!=nil||json.Unmarshal(data,&s)!=nil||!directory.MatchString(s.Current.Directory)||!stable.MatchString(s.Current.Version){return state{},invalid}
    return s,nil
}
func (m *Manager)write(s state)error{
    f,e:=os.CreateTemp(m.dir,".switch-");if e!=nil{return e};defer os.Remove(f.Name())
    if e=json.NewEncoder(f).Encode(s);e==nil{e=f.Sync()}
    if err:=f.Close();e==nil{e=err};if e!=nil{return e}
    if e=os.Rename(f.Name(),filepath.Join(m.dir,"current.json"));e!=nil{return e}
    // The pointer is already visible. A directory sync failure must never
    // cause the caller to delete the now-active files.
    if dir,err:=os.Open(m.dir);err==nil{dir.Sync();dir.Close()}
    return nil
}
func (m *Manager)lock()(func(),error){
    for _,p:=range []string{m.root,filepath.Dir(m.dir),m.dir}{if e:=store.SecureDir(p);e!=nil{return nil,e}}
    return (store.Store{Root:m.dir}).Lock("install")
}

func (m *Manager)verified(v version)(*os.File,error){
    if !directory.MatchString(v.Directory)||!stable.MatchString(v.Version){return nil,invalid}
    if v.Protocol!=mobileapi.Protocol||v.Arch!=runtime.GOARCH{return nil,incompatible}
    root:=filepath.Join(m.dir,v.Directory)
    for _,dir:=range []string{"","bin","resources","resources/sqlite"}{if private(filepath.Join(root,dir))!=nil{return nil,invalid}}
    var lease *os.File
    for _,name:=range []string{mobileapi.Worker,mobileapi.Executable}{
        f,e:=file(filepath.Join(root,name),48<<20);if e!=nil{return nil,invalid}
        sum:=sha256.New()
        _,e=io.Copy(sum,io.LimitReader(f,48<<20+1))
        expected:=v.WorkerSHA256;if name==mobileapi.Executable{expected=v.SHA256}
        if e!=nil||fmt.Sprintf("%x",sum.Sum(nil))!=expected{f.Close();return nil,invalid}
        if name==mobileapi.Worker{f.Close();continue}
        if syscall.Flock(int(f.Fd()),syscall.LOCK_SH|syscall.LOCK_NB)!=nil{f.Close();return nil,invalid}
        image,err:=macho.NewFile(f)
        if err!=nil||image.Type!=macho.TypeExec||image.Cpu!=map[string]macho.Cpu{"arm64":macho.CpuArm64,"amd64":macho.CpuAmd64}[runtime.GOARCH]||m.verify(f.Name())!=nil{
            f.Close();return nil,invalid
        }
        lease=f
    }
    return lease,nil
}

func (m *Manager)acquire()(*os.File,version,error){
    if _,e:=m.read();e!=nil{return nil,version{},e}
    unlock,e:=m.lock();if e!=nil{return nil,version{},e};defer unlock()
    s,e:=m.read();if e!=nil{return nil,version{},e}
    f,e:=m.verified(s.Current)
    return f,s.Current,e
}

// Only two regular files are allowed. No archive path is resolved before
// matching the complete allowlist. Ignore archive owners and permission bits.
func unpack(root string,data []byte,v *version)error{
    input:=bytes.NewReader(data)
    z,e:=gzip.NewReader(input);if e!=nil{return invalid};defer z.Close();z.Multistream(false)
    stream:=&io.LimitedReader{R:z,N:65<<20}
    t:=tar.NewReader(stream)
    remaining:=map[string]*string{mobileapi.Executable:&v.SHA256,mobileapi.Worker:&v.WorkerSHA256}
    for {
        h,e:=t.Next();if e==io.EOF{break}
        if e!=nil||h.Typeflag!=tar.TypeReg||remaining[h.Name]==nil||h.Size<=0||h.Size>48<<20{return invalid}
        mode:=os.FileMode(0600);if h.Name==mobileapi.Executable{mode=0700}
        path:=filepath.Join(root,h.Name)
        if e=os.MkdirAll(filepath.Dir(path),0700);e!=nil{return e}
        f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,mode);if e!=nil{return e}
        sum:=sha256.New()
        n,e:=io.Copy(io.MultiWriter(f,sum),t);if e==nil{e=f.Sync()}
        if err:=f.Close();e!=nil||err!=nil||n!=h.Size{return invalid}
        *remaining[h.Name]=fmt.Sprintf("%x",sum.Sum(nil));delete(remaining,h.Name)
    }
    rest,e:=io.ReadAll(io.LimitReader(stream,16385))
    if e!=nil||len(rest)>16384||len(bytes.Trim(rest,"\x00"))!=0||stream.N==0||input.Len()!=0||len(remaining)!=0{return invalid}
    return nil
}

func (m *Manager)activate(cmd *cobra.Command,a asset,data []byte,upgrading bool)error{
    if len(data)!=a.Size||len(data)>maxArchive||fmt.Sprintf("%x",sha256.Sum256(data))!=a.Digest{return invalid}
    unlock,e:=m.lock();if e!=nil{return e};defer unlock()
    old,e:=m.read()
    if upgrading&&e!=nil{return e}
    if e!=nil&&!errors.Is(e,missing)&&!errors.Is(e,invalid){return e}
    if old.Current.Version!=""{
        order,err:=upgrade.Compare(a.Version,old.Current.Version);if err!=nil{return invalid}
        if order<0{return errors.New("refusing mobile-devices plugin downgrade")}
    }
    path,e:=os.MkdirTemp(m.dir,"release-");if e!=nil{return e}
    active:=false
    defer func(){if !active{os.RemoveAll(path)}}()
    v:=version{Version:a.Version,Arch:runtime.GOARCH,Protocol:mobileapi.Protocol,Directory:filepath.Base(path)}
    if e=unpack(path,data,&v);e!=nil{return e}
    lease,e:=m.verified(v);if e!=nil{return e};defer lease.Close()
    if e=handshake(cmd,lease,v);e!=nil{return e}
    next:=state{Current:v,Previous:old.Current}
    if e=cmd.Context().Err();e!=nil{return e}
    if e=m.write(next);e!=nil{return e}
    active=true
    m.prune(next)
    return nil
}

// An active process keeps its executable locked even when the pointer changes.
func (m *Manager)prune(s state){
    entries,_:=os.ReadDir(m.dir)
    for _,entry:=range entries{
        name:=entry.Name()
        if !entry.IsDir()||!directory.MatchString(name)||name==s.Current.Directory||name==s.Previous.Directory{continue}
        root:=filepath.Join(m.dir,name)
        if private(root)!=nil||private(filepath.Join(root,"bin"))!=nil{continue}
        f,e:=file(filepath.Join(root,mobileapi.Executable),48<<20);if e!=nil{continue}
        if syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)==nil{os.RemoveAll(root)}
        f.Close()
    }
}
