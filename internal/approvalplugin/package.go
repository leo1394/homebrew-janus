//go:build (linux || darwin) && !janus_no_plugins

package approvalplugin

import (
    "bytes"
    "context"
    "crypto/sha256"
    "debug/elf"
    "debug/macho"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "regexp"
    "runtime"
    "strings"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
)

// Only the signed / administrator-provisioned Core can pin an offline build.
// No environment variable, adjacent checksum file or PATH lookup is trusted.
var OfflineSHA256 string

const maxSize=48<<20
var versionPattern=regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")
var digestPattern=regexp.MustCompile("^[a-f0-9]{64}$")
var invalid=errors.New("APPROVAL_PLUGIN_INVALID: verify publisher, digest, platform and protocol")

type release struct{
    Version,SHA256 string
    Protocol int
    Offline bool
}

func sum(b []byte)string{return fmt.Sprintf("%x",sha256.Sum256(b))}

func parseRelease(data []byte)(download.Asset,release,error){
    return parseTarget(data,metadata.Version)
}

func parseTarget(data []byte,target string)(download.Asset,release,error){
    var index struct{
        Tag string `json:"tag_name"`
        Draft,Prerelease bool
        Assets []struct{Name,Digest string; Size int64}
    }
    var asset download.Asset
    var r release
    if json.Unmarshal(data,&index)!=nil||index.Draft||index.Prerelease||!strings.HasPrefix(index.Tag,"v")||
        !versionPattern.MatchString(index.Tag[1:]){return asset,r,invalid}
    arch:=map[string]string{"arm64":"arm64","amd64":"x86_64"}[runtime.GOARCH]
    suffix:="_"+runtime.GOOS+"_"+arch
    for _,a:=range index.Assets{
        v:=strings.TrimSuffix(strings.TrimPrefix(a.Name,"janus-approval_"),suffix)
        if !versionPattern.MatchString(v)||a.Name!="janus-approval_"+v+suffix{continue}
        if !download.MatchingTarget(index.Tag,v,target){return asset,r,invalid}
        digest,ok:=strings.CutPrefix(a.Digest,"sha256:")
        if !ok||!digestPattern.MatchString(digest)||a.Size<=0||a.Size>maxSize||r.Version!=""{return asset,r,invalid}
        asset=download.Asset{URL:metadata.Repository+"/releases/download/"+index.Tag+"/"+a.Name,
            SHA256:digest,Size:a.Size,Limit:maxSize,Slot:"janus-approval-"+runtime.GOOS+"-"+arch,Label:"Janus Remote Approval "+v}
        r=release{v,digest,api.Protocol,false}
    }
    if r.Version==""{return asset,r,errors.New("no remote-approval executable in the matching Core release for this host")}
    return asset,r,nil
}

func fetch(ctx context.Context,file string,out io.Writer)([]byte,release,error){
    if file!=""{
        if !digestPattern.MatchString(OfflineSHA256){return nil,release{},invalid}
        b,err:=regular(file,false)
        if err!=nil||sum(b)!=OfflineSHA256{return nil,release{},invalid}
        return b,release{metadata.Version,OfflineSHA256,api.Protocol,true},nil
    }
    data,err:=download.Metadata(ctx,download.PluginURL())
    if err!=nil{return nil,release{},err}
    asset,r,err:=parseRelease(data)
    if err!=nil{return nil,r,err}
    b,err:=download.Archive(ctx,asset,out)
    if err!=nil||sum(b)!=r.SHA256{return nil,r,invalid}
    return b,r,nil
}

func verify(ctx context.Context,path string,r release)([]byte,error){
    return verifyWithTicket(ctx,path,r,true)
}

func verifyWithTicket(ctx context.Context,path string,r release,online bool)([]byte,error){
    if !versionPattern.MatchString(r.Version)||r.Protocol!=api.Protocol||!digestPattern.MatchString(r.SHA256){return nil,invalid}
    b,err:=regular(path,true)
    if err!=nil||sum(b)!=r.SHA256{return nil,invalid}
    if runtime.GOOS=="linux"{
        image,e:=elf.NewFile(bytes.NewReader(b))
        if e!=nil||image.Type!=elf.ET_EXEC||image.Machine!=map[string]elf.Machine{"amd64":elf.EM_X86_64,"arm64":elf.EM_AARCH64}[runtime.GOARCH]{return nil,invalid}
    }else{
        image,e:=macho.NewFile(bytes.NewReader(b))
        if e!=nil||image.Type!=macho.TypeExec||image.Cpu!=map[string]macho.Cpu{"amd64":macho.CpuAmd64,"arm64":macho.CpuArm64}[runtime.GOARCH]{return nil,invalid}
        self,e:=os.Executable();if e!=nil{return nil,invalid}
        info,e:=exec.CommandContext(ctx,"/usr/bin/codesign","-dv","--verbose=4",self).CombinedOutput()
        team:=regexp.MustCompile("(?m)^TeamIdentifier=([A-Z0-9]{10})$").FindSubmatch(info)
        if e!=nil||team==nil{return nil,invalid}
        rule:=`=anchor apple generic and certificate leaf[subject.OU] = "`+string(team[1])+`" and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and identifier "com.janus.ai.approval.agent"`
        published:=!r.Offline||r.SHA256!=OfflineSHA256
        if published{rule+=" and notarized"}
        ctx,cancel:=context.WithTimeout(ctx,25*time.Second);defer cancel()
        if exec.CommandContext(ctx,"/usr/bin/codesign","--verify","--strict","-R",rule,path).Run()!=nil{
            // Fetch a missing ticket on a cold Mac with the same publisher and notarization requirement.
            if !online||!published||exec.CommandContext(ctx,"/usr/bin/codesign","--verify","--strict","--check-notarization","-R",rule,path).Run()!=nil{return nil,invalid}
        }
    }
    return b,nil
}

func handshake(ctx context.Context,path string,r release)error{
    // The startup check has no access to the Janus caller's environment.
    ctx,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
    cmd:=exec.CommandContext(ctx,path,"--plugin-info")
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    if err:=demote(cmd);err!=nil{return err}
    data,err:=cmd.Output()
    if err!=nil||string(data)!=fmt.Sprintf("approval %s %d\n",r.Version,r.Protocol){return invalid}
    return nil
}
