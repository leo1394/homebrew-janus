package upgrade

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "context"
    "crypto/sha256"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "runtime"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
)

func prepareRelease(ctx context.Context,next string,stderr io.Writer)(string,func(),error){
    if _,err:=parse(next);err!=nil{return "",nil,err}
    if (runtime.GOOS!="darwin"&&runtime.GOOS!="linux")||(runtime.GOARCH!="arm64"&&runtime.GOARCH!="amd64"){return "",nil,fmt.Errorf("no precompiled release for %s/%s",runtime.GOOS,runtime.GOARCH)}
    arch:=runtime.GOARCH;if arch=="amd64"{arch="x86_64"}
    asset:="janus_"+next+"_"+runtime.GOOS+"_"+arch+".tar.gz"
    base:=metadata.Repository+"/releases/download/v"+next+"/"
    checksums,err:=download.Metadata(ctx,base+"SHA256SUMS");if err!=nil{return "",nil,fmt.Errorf("release checksum download: %w",err)}
    digest,err:=checksum(checksums,asset);if err!=nil{return "",nil,err}
    archive,err:=download.Archive(ctx,download.Asset{URL:base+asset,SHA256:digest,Limit:128<<20,Slot:"janus-"+arch,Label:"Janus "+next},stderr)
    if err!=nil{return "",nil,fmt.Errorf("release archive download: %w",err)}
    temp:=""
    if runtime.GOOS=="linux"{temp="/var/tmp"}
    directory,err:=os.MkdirTemp(temp,"janus-upgrade-");if err!=nil{return "",nil,err}
    cleanup:=func(){_ = os.RemoveAll(directory)}
    unpack:=unpackRelease
    if runtime.GOOS=="linux"{unpack=unpackUbuntu}
    if err:=unpack(archive,directory);err!=nil{cleanup();return "",nil,err}
    return directory,cleanup,nil
}
func checksum(manifest []byte,name string)(string,error){
    expected:="";count:=0
    for _,line:=range strings.Split(string(manifest),"\n"){
        fields:=strings.Fields(line);if len(fields)==2&&strings.TrimPrefix(fields[1],"*")==name{expected=fields[0];count++}
    }
    if count!=1{return "",fmt.Errorf("missing or duplicate SHA256 for %s",name)}
    return expected,nil
}
func verifyChecksum(data,manifest []byte,name string)error{
    expected,err:=checksum(manifest,name);if err!=nil{return err}
    if expected!=fmt.Sprintf("%x",sha256.Sum256(data)){return fmt.Errorf("missing, duplicate or mismatched SHA256 for %s",name)};return nil
}
func unpackRelease(archive []byte,directory string)error{
    required:=map[string]bool{"bin/janus":true,"libexec/janus-keychain":true,"share/janus/install.sh":true,"SHA256SUMS":true}
    allowed:=map[string]bool{"bin/janus":true,"libexec/janus-keychain":true,"libexec/janus-keychain-migrate":true,"share/janus/install.sh":true,"SHA256SUMS":true}
    return unpackFiles(archive,directory,required,allowed,"SHA256SUMS")
}

func unpackUbuntu(archive []byte,directory string)error{
    files:=map[string]bool{"janus":true,"janus-approval-core":true,"janus-approval":true,"janus-approval.service":true,"janus-approval-core.service":true,"janus-approval.socket":true,"install.sh":true,"checksums":true}
    return unpackFiles(archive,directory,files,files,"checksums")
}

func unpackFiles(archive []byte,directory string,required,allowed map[string]bool,manifestName string)error{
    seen:=map[string]bool{}
    compressed,err:=gzip.NewReader(bytes.NewReader(archive));if err!=nil{return err};defer compressed.Close()
    reader:=tar.NewReader(compressed);var total int64
    for {
        header,err:=reader.Next();if err==io.EOF{break};if err!=nil{return err}
        if !allowed[header.Name]||seen[header.Name]||header.Typeflag!=tar.TypeReg{return fmt.Errorf("unsafe or unexpected release entry: %s",header.Name)}
        if header.Size<0||header.Size>(256<<20)-total{return fmt.Errorf("release payload exceeds size limit")}
        total+=header.Size
        path:=filepath.Join(directory,filepath.FromSlash(header.Name))
        if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return err}
        file,err:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0700);if err!=nil{return err}
        _,copyErr:=io.Copy(file,reader);closeErr:=file.Close();if copyErr!=nil{return copyErr};if closeErr!=nil{return closeErr}
        seen[header.Name]=true
    }
    for name:=range required{if !seen[name]{return fmt.Errorf("release payload missing %s",name)}}
    manifest,err:=os.ReadFile(filepath.Join(directory,manifestName));if err!=nil{return err}
    for name:=range seen{if name==manifestName{continue};data,err:=os.ReadFile(filepath.Join(directory,filepath.FromSlash(name)));if err!=nil{return err};if err:=verifyChecksum(data,manifest,name);err!=nil{return err}}
    return nil
}
