package upgrade

import (
    "bytes"
    "context"
    "crypto"
    "crypto/rsa"
    "crypto/sha256"
    "crypto/x509"
    _ "embed"
    "encoding/binary"
    "encoding/pem"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "runtime"
    "slices"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
)

// Pinned public key from the notarized Developer ID release. Never take a
// verification key from a user cache, command option or the download itself.
//go:embed publisher.pem
var publisherPEM []byte

const signatureDomain="Janus Confidential CLI release v1\n"+metadata.Repository+"\n"
const maxBundle=256<<20

type bundle struct{
    version string
    sums,signature []byte
    files map[string][]byte
}

func verifyManifest(v string,sums,signature []byte)error{
    block,_:=pem.Decode(publisherPEM)
    if block==nil{return errors.New("missing release verification key")}
    key,err:=x509.ParsePKIXPublicKey(block.Bytes);if err!=nil{return err}
    public,ok:=key.(*rsa.PublicKey);if !ok{return errors.New("invalid release verification key")}
    return verifySignature(public,v,sums,signature)
}

func verifySignature(public *rsa.PublicKey,v string,sums,signature []byte)error{
    if _,err:=parse(v);err!=nil||strings.HasPrefix(v,"v")||len(v)>64||len(sums)==0||len(sums)>1<<20{return errors.New("invalid signed release metadata")}
    h:=sha256.New()
    io.WriteString(h,signatureDomain+"v"+v+"\n")
    h.Write(sums)
    if rsa.VerifyPKCS1v15(public,crypto.SHA256,h.Sum(nil),signature)!=nil{return errors.New("invalid release signature")}
    return nil
}

func releaseBase(v string)string{return metadata.Repository+"/releases/download/v"+v+"/"}

func signedManifest(ctx context.Context,d dependencies,v string)(*bundle,error){
    if order,err:=Compare(v,"0.6.1");err!=nil||order<=0{return nil,errors.New("this version predates signed offline packages")}
    base:=releaseBase(v)
    sums,err:=d.fetch(ctx,base+"SHA256SUMS");if err!=nil{return nil,fmt.Errorf("release checksum download: %w",err)}
    sig,err:=d.fetch(ctx,base+"SHA256SUMS.sig");if err!=nil{return nil,fmt.Errorf("release signature download: %w",err)}
    if err=d.verify(v,sums,sig);err!=nil{return nil,err}
    return &bundle{v,sums,sig,map[string][]byte{}},nil
}

func platformArch()string{
    if runtime.GOARCH=="amd64"{return "x86_64"}
    return runtime.GOARCH
}

func coreName(v string)string{return "janus_"+v+"_"+runtime.GOOS+"_"+platformArch()+".tar.gz"}

func pluginName(name,v string)(string,error){
    switch name{
    case "remote-approval":return "janus-approval_"+v+"_"+runtime.GOOS+"_"+platformArch(),nil
    case "mobile-devices":
        if runtime.GOOS=="darwin"{return "janus-mobile_"+v+"_darwin_"+platformArch()+".tar.gz",nil}
    }
    return "",errors.New("unsupported upgrade component")
}

func(b *bundle)assets(destination target,core bool,plan []pending)([]download.Asset,error){
    var assets []download.Asset
    add:=func(name,slot,label string,limit int64)error{
        digest,err:=checksum(b.sums,name);if err!=nil{return err}
        assets=append(assets,download.Asset{URL:releaseBase(b.version)+name,SHA256:digest,Slot:slot,Label:label+" "+b.version,Limit:limit})
        return nil
    }
    if core{
        name,slot:=coreName(b.version),"janus-"+platformArch()
        if destination.brew!=""{
            var err error
            name,_,err=bottleAsset(b.sums,b.version,strings.TrimSuffix(destination.formula,"/janus"));if err!=nil{return nil,err}
            slot="janus-bottle"
        }
        if err:=add(name,slot,"Janus",128<<20);err!=nil{return nil,err}
    }
    for _,p:=range plan{
        name,err:=pluginName(p.Name,b.version);if err!=nil{return nil,err}
        slot,label,limit:="janus-approval-"+runtime.GOOS+"-"+platformArch(),"Janus Remote Approval",int64(48<<20)
        if p.Name=="mobile-devices"{slot,label,limit="janus-mobile-"+runtime.GOARCH,"Janus Mobile Devices",32<<20}
        if err=add(name,slot,label,limit);err!=nil{return nil,err}
    }
    return assets,nil
}

func prepareBundle(ctx context.Context,d dependencies,b *bundle,next string,destination target,core bool,plan []pending,out io.Writer)(*bundle,error){
    online:=b==nil
    if online{
        var err error
        b,err=signedManifest(ctx,d,next);if err!=nil{return nil,err}
    }
    assets,err:=b.assets(destination,core,plan);if err!=nil{return nil,err}
    for _,a:=range assets{
        name:=filepath.Base(a.URL)
        if online{
            data,e:=d.archive(ctx,a,out);if e!=nil{return nil,fmt.Errorf("release archive download (%s): %w",name,e)}
            b.files[name]=data
        }
        data:=b.files[name]
        if len(data)==0||int64(len(data))>a.Limit{return nil,fmt.Errorf("missing or oversized offline component %s",name)}
        if e:=verifyChecksum(data,b.sums,name);e!=nil{return nil,e}
    }
    for _,p:=range plan{
        if p.Preflight==nil{continue}
        name,e:=pluginName(p.Name,next);if e!=nil{return nil,e}
        if e=p.Preflight(ctx,next,b.files[name],online);e!=nil{return nil,fmt.Errorf("prepare %s: %w",p.Name,e)}
    }
    return b,nil
}

// A length-delimited stream, never an extracted user-supplied directory.
// Only the signed bytes selected by the receiving host can be installed.
func(b *bundle)reader()io.Reader{
    var fields []io.Reader
    add:=func(data []byte){
        fields=append(fields,bytes.NewReader(binary.BigEndian.AppendUint32(nil,uint32(len(data)))),bytes.NewReader(data))
    }
    add([]byte("JANUS1"));add([]byte(b.version));add(b.sums);add(b.signature)
    var names []string
    for name:=range b.files{names=append(names,name)}
    slices.Sort(names)
    for _,name:=range names{add([]byte(name));add(b.files[name])}
    add(nil)
    return io.MultiReader(fields...)
}

type verifier func(string,[]byte,[]byte)error

func readBundle(input io.Reader,verify verifier)(*bundle,error){
    r:=&io.LimitedReader{R:input,N:maxBundle+1}
    read:=func(limit uint32)([]byte,error){
        var n uint32
        if err:=binary.Read(r,binary.BigEndian,&n);err!=nil{return nil,err}
        if n>limit||int64(n)>=r.N{return nil,errors.New("oversized offline package")}
        data:=make([]byte,int(n))
        _,err:=io.ReadFull(r,data)
        return data,err
    }
    magic,err:=read(6);if err!=nil||string(magic)!="JANUS1"{return nil,errors.New("invalid Janus offline package")}
    v,err:=read(64);if err!=nil{return nil,err}
    sums,err:=read(1<<20);if err!=nil{return nil,err}
    sig,err:=read(1024);if err!=nil{return nil,err}
    if err=verify(string(v),sums,sig);err!=nil{return nil,err}
    b:=&bundle{string(v),sums,sig,map[string][]byte{}}
    for {
        raw,e:=read(255);if e!=nil{return nil,e}
        if len(raw)==0{break}
        name:=string(raw)
        if len(b.files)>=3||b.files[name]!=nil||filepath.Base(name)!=name{return nil,errors.New("unexpected or duplicate offline asset")}
        data,e:=read(128<<20);if e!=nil{return nil,e}
        if e=verifyChecksum(data,sums,name);e!=nil{return nil,e}
        b.files[name]=data
    }
    if n,e:=io.CopyN(io.Discard,r,1);n!=0||e!=io.EOF||r.N==0||len(b.files)==0{return nil,errors.New("invalid offline package boundary")}
    return b,nil
}

func openBundle(path string,in io.Reader,verify verifier)(*bundle,error){
    if path=="-"{return readBundle(in,verify)}
    f,err:=os.Open(path);if err!=nil{return nil,err}
    defer f.Close()
    info,err:=f.Stat()
    if err!=nil||!info.Mode().IsRegular()||info.Size()>maxBundle{return nil,errors.New("expected a regular Janus offline package")}
    return readBundle(f,verify)
}

func(b *bundle)save(path string)error{
    tmp,err:=os.CreateTemp(filepath.Dir(path),".janus-download-");if err!=nil{return err}
    defer os.Remove(tmp.Name())
    n,err:=io.Copy(tmp,b.reader())
    if err==nil&&n>maxBundle{err=errors.New("offline package too large")}
    if err==nil{err=tmp.Sync()}
    if e:=tmp.Close();err==nil{err=e}
    if err!=nil{return err}
    // Publish atomically without following symlinks or replacing existing files.
    return os.Link(tmp.Name(),path)
}
