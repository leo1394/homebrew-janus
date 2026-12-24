package linuxssh

import (
    "bytes"
    "context"
    "crypto/tls"
    "crypto/x509"
    "regexp"
    "strings"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "net"
    "net/netip"
    "os"
    "syscall"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "golang.org/x/term"

    assets "github.com/leo1394/homebrew-janus/deploy/approval"
    plugin "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/spf13/cobra"
)

const phoneDir="/etc/janus-approval"
const phoneState="/var/lib/janus-approval"
const bundled="/usr/local/libexec/janus-approval.bundle"

func privateEndpoint()(string,error){
    if dev,e:=net.InterfaceByName("tailscale0");e==nil{
        addrs,_:=dev.Addrs()
        for _,a:=range addrs{
            p,err:=netip.ParsePrefix(a.String())
            if err==nil&&netip.MustParsePrefix("100.64.0.0/10").Contains(p.Addr()){return net.JoinHostPort(p.Addr().String(),"28443"),nil}
        }
    }
    return "",errors.New("connect this computer and your phone to the same Tailscale network, then retry Janus registration")
}

func certificate()(identity,error){
    var result identity
    const tool="/usr/bin/tailscale"
    var status struct{Self struct{DNSName string}}
    data,err:=command(tool,"status","--json").Output()
    if err!=nil||json.Unmarshal(data,&status)!=nil{return result,errors.New("connect Tailscale and enable HTTPS certificates before pairing")}
    domain:=strings.ToLower(strings.TrimSuffix(status.Self.DNSName,"."))
    if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,239}\.ts\.net$`).MatchString(domain){return result,errors.New("a private Tailscale host name is required for phone approval")}
    if err=confirm("Request a trusted certificate for "+domain+"? The host name will appear in public certificate transparency logs.");err!=nil{return result,err}
    dir,err:=os.MkdirTemp("/run","janus-cert-");if err!=nil{return result,err};defer os.RemoveAll(dir)
    c:=command(tool,"cert","--min-validity=240h","--cert-file="+dir+"/cert","--key-file="+dir+"/key",domain)
    if c.Run()!=nil{return result,errors.New("Janus could not obtain the certificate; check Tailscale HTTPS settings")}
    result.Domain=domain
    result.Certificate,err=os.ReadFile(dir+"/cert");if err!=nil{return result,err}
    result.Key,err=os.ReadFile(dir+"/key");if err!=nil{return result,err}
    cert,err:=tls.X509KeyPair(result.Certificate,result.Key);if err!=nil{return result,err}
    pool:=x509.NewCertPool()
    pool.AppendCertsFromPEM(result.Certificate)
    leaf,err:=x509.ParseCertificate(cert.Certificate[0]);if err!=nil{return result,err}
    if _,err=leaf.Verify(x509.VerifyOptions{DNSName:domain,Intermediates:pool});err!=nil{return result,err}
    fmt.Fprintf(os.Stderr,"Phone certificate valid until %s. Run janus approval pair before expiry to renew.\n",leaf.NotAfter.Format("2006-01-02"))
    return result,nil
}

func pairWorker(args []string)error{
    if len(args)!=1||os.Getuid()==0{return os.ErrPermission}
    endpoint,err:=privateEndpoint();if err!=nil{return err}
    l,err:=net.Listen("tcp4",endpoint);if err!=nil{return err};defer l.Close()
    var material identity
    if err=json.NewDecoder(os.Stdin).Decode(&material);err!=nil{return err}
    defer clear(material.Key)
    cert,err:=tls.X509KeyPair(material.Certificate,material.Key);if err!=nil{return err}
    result,err:=enroll(l,args[0],material.Domain,cert,displayInvite);if err!=nil{return err}
    _,err=os.Stdout.Write(result)
    return err
}

func configurePhone(host string,uid uint32)error{
    for _,path:=range []string{phoneDir+"/server.crt",phoneDir+"/trusted-phone",vault+"/janus-tls-key.cred",units+"janus-approval.service",phoneState,"/usr/local/libexec/janus-approval"}{
        if _,err:=os.Lstat(path);!os.IsNotExist(err){return errors.New("existing phone installation detected; restore its Janus approval configuration before pairing")}
    }
    endpoint,err:=privateEndpoint();if err!=nil{return err}
    if err=secureDir(phoneDir,0755);err!=nil{return err}
    accountID,err:=account("janus-approval");if err!=nil{return err}
    if _,err=account("janus-approval-core");err!=nil{return err}
    worker,err:=account("janus-ssh-pair");if err!=nil{return err}
    pair,err:=certificate();defer clear(pair.Key)
    if err!=nil{return err}
    payload,err:=json.Marshal(pair);if err!=nil{return err};defer clear(payload)
    c:=command(program,"__ssh-pair",host)
    c.Stdin=bytes.NewReader(payload)
    c.SysProcAttr=&syscall.SysProcAttr{Credential:worker}
    c.Stderr=os.Stderr
    pub,err:=c.Output()
    if err!=nil{return errors.New("Janus could not complete pairing; check phone connectivity and retry")}
    if len(pub)!=65{return errors.New("invalid phone identity")}
    key,err:=encrypt("tls-key",pair.Key);if err!=nil{return err}
    cfg,_:=json.Marshal(map[string]any{"UID":uid,"Host":host,"Listen":endpoint,"PairDomain":pair.Domain,"Phone":base64.StdEncoding.EncodeToString(pub)})
    if err=os.Mkdir(phoneState,0700);err!=nil{return err}
    lock:=phoneState+"/transport.lock"
    create:=func()error{
        if e:=os.WriteFile(lock,nil,0600);e!=nil{return e}
        if e:=os.Chown(lock,int(accountID.Uid),int(accountID.Gid));e!=nil{return e}
        if e:=os.Chown(phoneState,int(accountID.Uid),int(accountID.Gid));e!=nil{return e}
        return system("daemon-reload")
    }
    return apply([]change{{phoneDir+"/config.json",cfg,0644},{phoneDir+"/trusted-phone",pub,0600},
        {phoneDir+"/server.crt",pair.Certificate,0644},{vault+"/janus-tls-key.cred",key,0600},
        {units+"janus-approval.service",assets.Service,0644},{directory+"/phone-owner",[]byte("janus\n"),0600}},create,func()error{
        os.Remove(lock);os.Remove(phoneState)
        return system("daemon-reload")
    })
}

func phone(r *registry,uid uint32)error{
    const path="/usr/local/libexec/janus-approval"
    cfg,err:=os.ReadFile(phoneDir+"/config.json")
    if os.IsNotExist(err){
        if err=configurePhone(r.Host,uid);err!=nil{return err}
        cfg,err=os.ReadFile(phoneDir+"/config.json")
    }
    var settings struct{Host string}
    if err!=nil||json.Unmarshal(cfg,&settings)!=nil||settings.Host==""{return errors.New("cannot verify Janus phone registration")}
    if _,err=os.Stat(phoneDir+"/trusted-phone");err!=nil{return errors.New("missing trusted phone; restore the original Janus phone registration")}
    r.Host=settings.Host
    action:="install"
    if existing,e:=os.ReadFile(path);e==nil{
        action="upgrade"
        if plugin.Ready()==nil&&fmt.Sprintf("%x",sha256.Sum256(existing))==plugin.OfflineSHA256{
            return nil
        }
    }else if !os.IsNotExist(e){return e}
    cmd:=&cobra.Command{}
    cmd.SetContext(context.Background())
    file:=""
    if b,e:=os.ReadFile(bundled);e==nil&&fmt.Sprintf("%x",sha256.Sum256(b))==plugin.OfflineSHA256{file=bundled}
    cmd.Flags().String("file",file,"")
    return plugin.Manage(cmd,action,func()error{return nil})
}

// Renew only installations created by this CLI. The trust anchor is unchanged.
// The regular approval pair command displays the new pin for the original phone.
func renewPhone()error{
    if !term.IsTerminal(0)||!term.IsTerminal(2){return errors.New("use a private administrator terminal")}
    guard,err:=lock(directory);if err!=nil{return err};defer guard.Close()
    data,err:=os.ReadFile(phoneDir+"/config.json");if err!=nil{return err}
    var cfg struct{PairDomain string}
    if json.Unmarshal(data,&cfg)!=nil||cfg.PairDomain==""{return errors.New("cannot verify the existing phone hostname")}
    old,err:=os.ReadFile(phoneDir+"/server.crt");if err!=nil{return err}
    pair,err:=certificate();defer clear(pair.Key)
    if err!=nil{return err}
    if pair.Domain!=cfg.PairDomain{return errors.New("the registered phone hostname changed; restore the original hostname")}
    if bytes.Equal(pair.Certificate,old){return nil}
    key,err:=encrypt("tls-key",pair.Key);if err!=nil{return err}
    busy,err:=lock(directory+"/sessions");if err!=nil{return err};defer busy.Close()
    accountID,err:=account("janus-approval");if err!=nil{return err}
    leases,err:=api.TransportLock(phoneState,accountID.Uid,true);if err!=nil{return err};defer leases.Close()
    reload:=func()error{
        if err:=system("restart","janus-approval.service");err!=nil{return err}
        for i:=0;i<40;i++{
            if plugin.Ready()==nil{return activate()}
            time.Sleep(250*time.Millisecond)
        }
        return plugin.ErrService
    }
    return apply([]change{{phoneDir+"/server.crt",pair.Certificate,0644},{vault+"/janus-tls-key.cred",key,0600}},reload,reload)
}
