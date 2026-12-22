package cli

import (
    "bufio"
    "crypto/sha256"
    "encoding/base64"
    "errors"
    "fmt"
    "net"
    "net/netip"
    "os"
    "path/filepath"
    "runtime"
    "strings"
    "time"

    plugin "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "github.com/spf13/cobra"
    "golang.org/x/term"
)

func approvalCommand()*cobra.Command{
    cmd:=&cobra.Command{Use:"approval",Short:"Manage device approval policies and phone pairing."}
    var manual,inline bool
    var phoneIP,transport string
    pair:=&cobra.Command{Use:"pair",Short:"Show a one-time invitation for Janus Approval on iPhone.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        socket:=api.Socket
        if runtime.GOOS=="darwin"{
            home,err:=os.UserHomeDir()
            if err!=nil||os.Geteuid()==0{return errors.New("pair from the signed-in Mac account without sudo")}
            socket=filepath.Join(home,"Library","Application Support","JanusApproval","pair.sock")
        }else if os.Geteuid()!=0{return errors.New("pairing requires a local administrator on the approval host")}
        if err:=plugin.Ready();err!=nil{return err}
        out,ok:=cmd.OutOrStdout().(*os.File)
        if !ok||!term.IsTerminal(int(out.Fd())){return errors.New("display the invitation in a private terminal")}
        if !cmd.Flags().Changed("transport")&&phoneIP==""&&plugin.AutoPairRelay(){transport="relay"}
        line:="PAIR"
        if transport=="relay"&&phoneIP==""{line="RELY"}else if transport!="private"{return errors.New("choose private or relay; --phone-ip requires private")}
        if phoneIP!=""{
            ip,err:=netip.ParseAddr(phoneIP)
            if err!=nil||!netip.MustParsePrefix("100.64.0.0/10").Contains(ip){return errors.New("expected the additional phone's Tailscale IPv4 address")}
            if _,err=policyCall(cmd.Context(),map[string]any{"op":"pair","ip":ip.String()});err!=nil{return err}
            line="ADD "+ip.String()
        }
        conn,err:=net.DialTimeout("unix",socket,3*time.Second)
        if err!=nil{return errors.New("approval service unavailable")}
        defer conn.Close()
        conn.SetDeadline(time.Now().Add(5*time.Second))
        if _,err=fmt.Fprintln(conn,line);err!=nil{return errors.New("pairing unavailable")}
        reader:=bufio.NewReader(conn)
        invite,prefix,err:=reader.ReadLine()
        if err!=nil||prefix||!api.ValidPairInvite(line,invite){
            return errors.New("pairing unavailable; check PairDomain and close other pairing windows")
        }
        if strings.HasPrefix(string(invite),"J3|"){
            parts:=strings.Split(string(invite),"|")
            node,e:=base64.StdEncoding.DecodeString(parts[7])
            if e!=nil||len(node)!=32{return errors.New("invalid node identity")}
            fmt.Fprintf(out,"Register %s · node %x · %s\n",parts[8],sha256.Sum256(node),parts[1])
        }
        fmt.Fprintln(out,"Janus · Scan privately · 3 min · Ctrl+C to cancel")
        if manual{
            fmt.Fprintln(out,string(invite))
        }else{
            if err:=plugin.Render(cmd.Context(),out,invite,inline);err!=nil{return err}
        }
        conn.SetDeadline(time.Now().Add(181*time.Second))
        result,_,err:=reader.ReadLine()
        if err!=nil||string(result)!="paired"{return errors.New("invitation expired or connection closed")}
        fmt.Fprintln(out,"✓ iPhone paired. This invitation has expired.")
        return nil
    }}
    pair.Flags().StringVar(&transport,"transport","private","Pair over private HTTPS or an explicitly configured relay")
    pair.Flags().BoolVar(&manual,"manual",false,"Show the one-time pairing string instead of a QR code")
    program:=os.Getenv("TERM_PROGRAM")
    pair.Flags().BoolVar(&inline,"inline",program=="iTerm.app"||program=="WezTerm"||os.Getenv("LC_TERMINAL")=="iTerm2","Render an inline image in iTerm2 or WezTerm (use --inline=false for text)")
    if runtime.GOOS=="darwin"{pair.Flags().StringVar(&phoneIP,"phone-ip","","Pair an additional approver at this Tailscale IPv4 address")}
    cmd.AddCommand(pair)
    plugin.ConfigureTransport(cmd)
    return cmd
}
