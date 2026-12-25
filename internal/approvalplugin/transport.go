//go:build darwin || linux

package approvalplugin

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "net/netip"
    "net/url"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "runtime"
    "strconv"
    "strings"
    "regexp"
    "time"

    approval "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/spf13/cobra"
)

type transportHost struct{
    dir string
    uid uint32
    store approval.PolicyStore
}

func localTransportHost()(transportHost,error){
    var h transportHost
    var account *user.User
    var err error
    if runtime.GOOS=="linux"{
        account,err=user.Lookup("janus-approval")
        h.dir="/var/lib/janus-approval"
    }else{
        id:=strconv.Itoa(os.Getuid())
        if os.Geteuid()==0{id=os.Getenv("SUDO_UID")}
        account,err=user.LookupId(id)
        if err==nil{h.dir=filepath.Join(account.HomeDir,"Library","Application Support","JanusApproval")}
    }
    if err!=nil{return h,errors.New("approval service account unavailable; on Mac run sudo from the signed-in account")}
    uid,e:=strconv.ParseUint(account.Uid,10,32)
    gid,g:=strconv.ParseUint(account.Gid,10,32)
    if e!=nil||g!=nil||uid==0||!filepath.IsAbs(h.dir){return h,errors.New("invalid approval service account")}
    h.uid=uint32(uid)
    h.store=approval.SystemPolicy(h.uid,uint32(gid))
    return h,nil
}

func(h transportHost)status()(approval.HostStatus,error){
    var s approval.HostStatus
    c,err:=net.DialTimeout("unix",filepath.Join(h.dir,"transport.sock"),time.Second)
    if err==nil{
        defer c.Close()
        c.SetDeadline(time.Now().Add(time.Second))
        err=json.NewDecoder(io.LimitReader(c,4096)).Decode(&s)
    }
    if err!=nil||!s.Valid(){return s,errors.New("approval service unavailable; install and start the matching janus-approval service")}
    return s,nil
}

func hasApprovalAddress(s approval.HostStatus)bool{
    private:=(s.Policy.Mode==approval.Private||s.Policy.Mode==approval.Dual)&&s.PrivateEndpoint!=""
    relay:=(s.Policy.Mode==approval.RelayOnly||s.Policy.Mode==approval.Dual)&&s.Policy.Origin!=""
    return private||relay
}

// Keep the effective transport stable through owner verification and the Keychain write.
func LockAddress()(*os.File,error){
    if err:=Ready();err!=nil{return nil,err}
    h,err:=localTransportHost()
    if err!=nil{return nil,ErrService}
    return h.lockApprovalAddress()
}

func(h transportHost)lockApprovalAddress()(*os.File,error){
    lock,err:=approval.TransportLock(h.dir,h.uid,false)
    if errors.Is(err,approval.Busy){return nil,err}
    if err!=nil{return nil,ErrService}
    s,err:=h.status()
    if err!=nil{lock.Close();return nil,ErrService}
    if !hasApprovalAddress(s){lock.Close();return nil,ErrAddress}
    if s.PairingRequired{lock.Close();return nil,ErrPairing}
    return lock,nil
}

func(h transportHost)restart(old int,want approval.HostPolicy,saved bool)error{
    ctx,cancel:=context.WithTimeout(context.Background(),40*time.Second)
    defer cancel()
    var cmd *exec.Cmd
    if runtime.GOOS=="linux"{
        cmd=exec.CommandContext(ctx,"/usr/bin/systemctl","restart","janus-approval.service")
    }else{
        cmd=exec.CommandContext(ctx,"/bin/launchctl","kickstart","-k",fmt.Sprintf("gui/%d/com.janus.ai.approval.dev.agent",h.uid))
    }
    cmd.Env=[]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
    if cmd.Run()!=nil{return errors.New("approval service restart failed")}
    for{
        s,err:=h.status()
        if err==nil&&s.PID!=old{
            if s.Saved==saved&&s.Policy==want{return nil}
            return errors.New("unexpected approval policy after restart")
        }
        select{
        case <-ctx.Done():return errors.New("approval service did not confirm the new policy")
        case <-time.After(250*time.Millisecond):
        }
    }
}

type transportOptions struct{
    origin,endpoint,address,bind string
    port int
}

func(o transportOptions)policy(s approval.HostStatus,mode string)(approval.HostPolicy,error){
    var empty approval.HostPolicy
    if o.endpoint!=""{
        u,err:=url.Parse(o.endpoint)
        if err!=nil||u.Scheme!="https"||o.endpoint!="https://"+u.Host||u.Port()==""||o.address!=""||o.port!=0{
            return empty,errors.New("private endpoint requires https://name:port without --private-address or --private-port")
        }
        o.address=u.Hostname()
        o.port,err=strconv.Atoi(u.Port())
        if err!=nil||o.port<1||o.port>65535{return empty,errors.New("invalid private endpoint port")}
    }
    if addr,err:=netip.ParseAddrPort(o.bind);err==nil{
        if addr.Port()==0||o.port!=0&&int(addr.Port())!=o.port{return empty,errors.New("conflicting or invalid private ports")}
        o.bind=addr.Addr().String()
        o.port=int(addr.Port())
    }
    if ip,err:=netip.ParseAddr(o.address);err==nil{
        if o.endpoint!=""||o.bind!=""{return empty,errors.New("use a TLS hostname for the endpoint and one Tailscale IP for the bind address")}
        o.address,o.bind="",ip.String()
    }
    if o.origin!=""{
        u,err:=url.Parse(o.origin)
        if err!=nil||u.Hostname()==""||strings.HasSuffix(u.Host,":"){return empty,errors.New("invalid relay origin")}
        if u.Port()!=""{
            port,err:=strconv.Atoi(u.Port())
            if err!=nil||port<1||port>65535{return empty,errors.New("invalid relay origin port")}
        }
    }
    if o.port<0||o.port>65535{return empty,errors.New("private port must be between 1 and 65535")}
    return s.WithAddresses(approval.Transport(mode),o.origin,strings.ToLower(o.address),o.bind,o.port)
}

func(h transportHost)apply(mode string,options transportOptions)(approval.HostStatus,error){
    var empty approval.HostStatus
    if os.Geteuid()!=0{return empty,errors.New("use sudo to change the approval transport")}
    lock,err:=approval.TransportLock(h.dir,h.uid,true)
    if err!=nil{
        if errors.Is(err,approval.Busy){return empty,err}
        return empty,errors.New("check the installed approval service and its transport lock")
    }
    defer lock.Close()
    s,err:=h.status();if err!=nil{return empty,err}
    previous,saved,err:=h.store.Load();if err!=nil{return empty,err}
    if saved!=s.Saved||saved&&previous!=s.Policy{return empty,errors.New("running and saved approval policies differ; check service configuration")}
    p,err:=options.policy(s,mode);if err!=nil{return empty,err}
    if p.Mode==approval.Private&&!s.RelayNode&&options.origin!=""{return empty,errors.New("initialize the relay origin with transport set relay or dual")}
    if p.Mode!=approval.Private&&(!s.RelayNode||p.Origin!=s.Policy.Origin||s.Policy.Mode==approval.Private){
        if options.origin==""&&(!saved||!s.RelayNode){return empty,errors.New("specify --relay-origin to enroll this node")}
        if err=h.admit(p);err!=nil{return empty,err}
    }
    if saved&&previous==p{return s,nil}
    if err=h.store.Save(p);err!=nil{return empty,fmt.Errorf("could not protect and save transport configuration: %w",err)}
    if err=h.restart(s.PID,p,true);err!=nil{
        if h.store.Restore(previous,saved)!=nil||h.restart(0,s.Policy,saved)!=nil{
            return empty,errors.New("transport change failed and recovery could not be verified; check the service before retrying")
        }
        return empty,errors.New("transport change failed; restored previous policy and service")
    }
    return h.status()
}

// The per-user Mac installation can coexist with an older janus in PATH.
const gatewayCLI=`"$HOME/Library/Application Support/JanusApproval/janus"`

func printTransport(out io.Writer,s approval.HostStatus)error{
    if s.Policy.Gateway&&!s.Saved{
        _,err:=fmt.Fprintf(out,"Gateway ready for setup. Replace the example origin and run:\n  sudo %s approval transport set relay --relay-origin https://relay.example\n",gatewayCLI)
        return err
    }
    source:="legacy"
    if s.Saved{source="protected"}
    direct,relay:="enabled","enabled"
    if s.Policy.Mode==approval.RelayOnly{direct="disabled"}
    if s.Policy.Mode==approval.Private{relay="disabled"}
    endpoint,listen,origin:="not configured",s.PrivateListen,s.Policy.Origin
    if s.Policy.Gateway{listen="disabled";endpoint="disabled"}
    if listen==""{listen="not reported (upgrade janus-approval)";endpoint=listen}
    if s.PrivateEndpoint!=""{endpoint="https://"+s.PrivateEndpoint}
    if origin==""{origin="not configured"}
    _,err:=fmt.Fprintf(out,"Transport: %s\nConfiguration: %s\n"+
        "Private direct: %s\nPrivate endpoint: %s\nPrivate bind: %s\n"+
        "Relay: %s\nRelay origin: %s\n",s.Policy.Mode,source,direct,endpoint,listen,relay,origin)
    if err==nil&&s.RelayNode{_,err=fmt.Fprintln(out,"Node identity: initialized")}
    if err==nil&&s.Policy.Gateway{
        _,err=fmt.Fprintln(out,"Push provider: gateway")
        if !s.PairingRequired&&err==nil{_,err=fmt.Fprintln(out,"Pairing: confirmed locally")}
    }
    if err==nil&&s.PairingRequired&&s.Policy.Gateway{
        _,err=fmt.Fprintf(out,"Pairing: required. Scan with the trusted administrator iPhone. Run without sudo:\n  %s approval pair --transport relay --inline\n",gatewayCLI)
        return err
    }
    if err==nil&&s.PairingRequired{
        transport:="private"
        if s.Policy.Mode!=approval.Private{transport="relay"}
        prefix:=""
        if runtime.GOOS=="linux"{prefix="sudo "}
        _,err=fmt.Fprintf(out,"Pairing: required. Scan a new QR code with the original phone: %sjanus approval pair --transport %s --inline\n",prefix,transport)
    }
    return err
}

func ConfigureTransport(parent *cobra.Command){
    var options transportOptions
    var port string
    run:=func(cmd *cobra.Command,args []string)error{
        if os.Geteuid()!=0&&(len(args)>0||runtime.GOOS=="linux"){return errors.New("run this approval transport command with sudo")}
        if err:=Ready();err!=nil{return err}
        h,err:=localTransportHost();if err!=nil{return err}
        var s approval.HostStatus
        if len(args)==0{s,err=h.status()}else{
            for _,flag:=range []string{"private-address","private-endpoint","private-bind","relay-origin"}{
                if cmd.Flags().Changed(flag)&&cmd.Flags().Lookup(flag).Value.String()==""{return errors.New("empty transport address")}
            }
            if cmd.Flags().Changed("private-port"){
                if !regexp.MustCompile("^[1-9][0-9]{0,4}$").MatchString(port){return errors.New("private port must be between 1 and 65535")}
                options.port,_=strconv.Atoi(port)
            }
            s,err=h.apply(args[0],options)
        }
        if err!=nil{return err}
        return printTransport(cmd.OutOrStdout(),s)
    }
    group:=&cobra.Command{Use:"transport",Short:"Inspect or configure this host's approval channels.",Args:cobra.NoArgs,RunE:run}
    set:=&cobra.Command{Use:"set private|relay|dual",Short:"Save as root and restart the idle approval service.",Args:cobra.MatchAll(cobra.ExactArgs(1),cobra.OnlyValidArgs),ValidArgs:[]string{"private","relay","dual"},RunE:run}
    set.Long="Save as root and restart the idle approval service. Joining a Relay requires its six-digit authenticator code at a foreground terminal. Changing a private address, port or relay origin suspends phone approval until the original phone scans a fresh invitation."
    set.Flags().StringVar(&options.address,"private-address","","Certificate DNS name or Tailscale IPv4 bind address")
    set.Flags().StringVar(&port,"private-port","","Private HTTPS port (1-65535)")
    set.Flags().StringVar(&options.endpoint,"private-endpoint","","Private HTTPS URL including port (https://name:port)")
    set.Flags().StringVar(&options.bind,"private-bind","","Local Tailscale IPv4 address, optionally with port")
    set.Flags().StringVar(&options.origin,"relay-origin","","HTTPS relay origin (new enrollment requires a six-digit Relay MFA code)")
    group.AddCommand(&cobra.Command{Use:"show",Short:"Show the host policy, private endpoint and relay origin.",Args:cobra.NoArgs,RunE:run},set)
    parent.AddCommand(group)
}

func AutoPairRelay()bool{
    h,err:=localTransportHost()
    if err!=nil{return false}
    s,err:=h.status()
    return err==nil&&s.Policy.Mode==approval.RelayOnly
}
