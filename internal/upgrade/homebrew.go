package upgrade

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "context"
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
    "strings"
    "time"
)

const janusTap="leo1394/tap"
const legacyJanusTap="leo1394/janus"

func officialTap(tap string)bool{return tap==janusTap||tap==legacyJanusTap}

// A local bottle needs neither tap updates nor a checkout of homebrew/core.
// Keep this policy local to brew, including when the caller disabled the API.
func brewCommand(ctx context.Context,brew string,args ...string)*exec.Cmd{
    cmd:=exec.CommandContext(ctx,brew,args...)
    for _,entry:=range os.Environ(){
        key,_,_:=strings.Cut(entry,"=")
        switch key{
        case "HOMEBREW_NO_INSTALL_FROM_API","HOMEBREW_NO_INSTALL_UPGRADE","HOMEBREW_API_AUTO_UPDATE_SECS","GIT_ALLOW_PROTOCOL":
            continue
        }
        cmd.Env=append(cmd.Env,entry)
    }
    cmd.Env=append(cmd.Env,"HOMEBREW_NO_AUTO_UPDATE=1","GIT_ALLOW_PROTOCOL=","HOMEBREW_API_AUTO_UPDATE_SECS=2147483647","HOMEBREW_NO_ANALYTICS=1",
        "HOMEBREW_NO_INSTALL_CLEANUP=1","HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1")
    cmd.WaitDelay=2*time.Second
    return cmd
}

func commandError(ctx context.Context,err error)error{
    if errors.Is(ctx.Err(),context.DeadlineExceeded)||errors.Is(err,context.DeadlineExceeded){return fmt.Errorf("timed out: %w",context.DeadlineExceeded)}
    if ctx.Err()!=nil{return ctx.Err()}
    return err
}

// The native publisher produces a universal bottle for each official tap.
// Its filename identifies the build host, so check the actual payload below.
var bottleTag=regexp.MustCompile("^[a-z0-9_]+$")

func bottleAsset(manifest []byte,next,tap string)(string,string,error){
    if !officialTap(tap){return "","",errors.New("unexpected Homebrew bottle owner")}
    prefix:="janus-"+next+"."
    // Homebrew rejects a local bottle from a different tap. The original
    // tap keeps the native double-dash filename after the split.
    if tap==legacyJanusTap{
        n,err:=Compare(next,"0.6.0");if err!=nil{return "","",err}
        if n>0{prefix="janus--"+next+"."}
    }
    name:=""
    for _,line:=range strings.Split(string(manifest),"\n"){
        fields:=strings.Fields(line);if len(fields)!=2{continue}
        candidate:=strings.TrimPrefix(fields[1],"*")
        tag,ok:=strings.CutPrefix(candidate,prefix);if !ok{continue}
        tag,ok=strings.CutSuffix(tag,".bottle.tar.gz");if !ok||!bottleTag.MatchString(tag){continue}
        if name!=""{return "","",errors.New("ambiguous Homebrew release bottles")}
        name=candidate
    }
    if name==""{return "","",errors.New("missing Homebrew release bottle")}
    digest,err:=checksum(manifest,name)
    return name,digest,err
}

func receiptTap(reader io.Reader)string{
    var receipt struct{Source struct{Tap string `json:"tap"`} `json:"source"`}
    if json.NewDecoder(reader).Decode(&receipt)!=nil{return ""}
    return receipt.Source.Tap
}

func verifyBottle(data []byte,next,tap string)error{
    compressed,err:=gzip.NewReader(bytes.NewReader(data));if err!=nil{return err};defer compressed.Close()
    reader:=tar.NewReader(compressed)
    prefix:="janus/"+next+"/"
    seen:=map[string]bool{}
    var total int64
    for {
        h,err:=reader.Next();if err==io.EOF{break};if err!=nil{return err}
        name,ok:=strings.CutPrefix(h.Name,prefix)
        if !ok||filepath.Clean(h.Name)!=strings.TrimSuffix(h.Name,"/")||seen[name]{return errors.New("unexpected Homebrew bottle path")}
        if h.Typeflag==tar.TypeDir{if h.Size!=0{return errors.New("invalid Homebrew bottle directory")};continue}
        if h.Typeflag!=tar.TypeReg||h.Size<0||h.Size>(256<<20)-total{return errors.New("invalid Homebrew bottle entry")}
        total+=h.Size;seen[name]=true
        switch{
        case name=="INSTALL_RECEIPT.json":
            if h.Size>1<<20||!officialTap(tap)||receiptTap(reader)!=tap{return errors.New("unexpected Homebrew bottle owner")}
        case strings.HasPrefix(name,"bin/")||strings.HasPrefix(name,"libexec/"):
            binary,err:=io.ReadAll(reader);if err!=nil{return err}
            fat,err:=macho.NewFatFile(bytes.NewReader(binary));if err!=nil{return fmt.Errorf("expected universal executable %s: %w",name,err)}
            compatible:=false
            for _,arch:=range fat.Arches{
                if runtime.GOARCH=="arm64"&&arch.Cpu==macho.CpuArm64||runtime.GOARCH=="amd64"&&arch.Cpu==macho.CpuAmd64{compatible=true}
            }
            if !compatible{return fmt.Errorf("incompatible Homebrew executable %s",name)}
        }
    }
    for _,name:=range []string{"INSTALL_RECEIPT.json",".brew/janus.rb","bin/janus","libexec/janus-keychain"}{
        if !seen[name]{return fmt.Errorf("Homebrew bottle missing %s",name)}
    }
    return nil
}

func prepareBottle(b *bundle,next,tap string)(string,func(),error){
    name,_,err:=bottleAsset(b.sums,next,tap);if err!=nil{return "",nil,err}
    data:=b.files[name]
    if err=verifyBottle(data,next,tap);err!=nil{return "",nil,err}
    dir,err:=os.MkdirTemp("","janus-bottle-");if err!=nil{return "",nil,err}
    cleanup:=func(){_ = os.RemoveAll(dir)}
    path:=filepath.Join(dir,name)
    if err=os.WriteFile(path,data,0600);err!=nil{cleanup();return "",nil,err}
    return path,cleanup,nil
}

// Only move the newly created, receipt-checked keg. Never force a link or
// uninstall all versions of a formula to recover one failed installation.
func rollbackBrew(d dependencies,dest target,next string,cause error)error{
    ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
    failed:=func(err error)error{return errors.Join(cause,fmt.Errorf("Homebrew recovery requires inspection: %w",err))}
    rack:=filepath.Dir(dest.keg)
    fresh:=filepath.Join(rack,next)
    st,e:=os.Lstat(fresh)
    if os.IsNotExist(e){return cause}
    if e!=nil||!st.IsDir(){return failed(errors.New("unexpected target keg"))}
    entries,e:=os.ReadDir(rack);if e!=nil{return failed(e)}
    for _,entry:=range entries{
        if entry.IsDir()&&entry.Name()!=next&&entry.Name()!=filepath.Base(dest.keg){return failed(errors.New("multiple previous kegs"))}
    }
    for _,path:=range []string{dest.keg,fresh}{
        receipt,e:=os.ReadFile(filepath.Join(path,"INSTALL_RECEIPT.json"))
        if e!=nil||receiptTap(bytes.NewReader(receipt))+"/janus"!=dest.formula{return failed(errors.New("keg ownership changed"))}
    }
    hold,e:=os.MkdirTemp(filepath.Dir(rack),".janus-rollback-");if e!=nil{return failed(e)}
    defer os.Remove(hold)
    if e=d.run(brewCommand(ctx,dest.brew,"unlink","janus"));e!=nil{return failed(e)}
    saved:=filepath.Join(hold,next)
    if e=os.Rename(fresh,saved);e!=nil{return failed(e)}
    if e=d.run(brewCommand(ctx,dest.brew,"link","janus"));e!=nil{
        return failed(errors.Join(e,os.Rename(saved,fresh)))
    }
    var path string
    if e=verifyCore(ctx,d,dest,d.version,&path);e!=nil{return failed(fmt.Errorf("%w; retained new keg at %s",e,saved))}
    if e=os.RemoveAll(saved);e!=nil{return failed(e)}
    return fmt.Errorf("restored Homebrew Janus v%s after failed update: %w",d.version,cause)
}
