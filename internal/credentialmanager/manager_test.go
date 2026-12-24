package credentialmanager

import (
    "bufio"
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "encoding/json"
    "encoding/xml"
    "io"
    "net"
    "strings"
    "sync/atomic"
    "testing"
    "time"

    api "github.com/leo1394/homebrew-janus/internal/approvalapi"
    "golang.org/x/crypto/ssh"
)

func fixture()Device{
    return Device{Endpoint:Endpoint{"test","127.0.0.1",22},ID:"demo",UID:1001,Revision:"1",Mode:"remote",Fingerprint:"SHA256:"+strings.Repeat("A",43)}
}

func TestProvisioning(t *testing.T){
    d:=fixture()
    m:=Manager{Host:"builder",Devices:[]Device{d}}
    if m.Validate()!=nil||!strings.Contains(m.Unit(),"trusted-phone")||strings.Contains(m.Policy(),"<action"){t.Fatal("remote config")}
    d.Mode="local"
    m.Devices[0]=d
    var policy struct{Action struct{ID string `xml:"id,attr"`} `xml:"action"`}
    if xml.Unmarshal([]byte(m.Policy()),&policy)!=nil||policy.Action.ID!=d.Action()||strings.Contains(m.Unit(),"trusted-phone"){t.Fatal("desktop policy")}
    d.Revision="2"
    if d.Action()==policy.Action.ID{t.Fatal("stale action")}
    for _,bad:=range []func(*Device){
        func(d *Device){d.ID="../bad"},func(d *Device){d.UID=0},func(d *Device){d.Mode="quorum"},
        func(d *Device){d.Fingerprint=""},func(d *Device){d.Host="host\nother"},func(d *Device){d.User="<user>"},
    }{
        d:=fixture();bad(&d);m.Devices[0]=d
        if m.Validate()==nil{t.Fatal("unsafe config accepted")}
    }
    m.Devices=[]Device{fixture(),fixture()}
    if m.Validate()==nil{t.Fatal("ambiguous device")}
    if _,err:=ReadConfig(strings.NewReader(`{"Host":"builder","Devices":[],"Password":"never"}`));err==nil{t.Fatal("unknown config")}
}

func TestAuthorization(t *testing.T){
    for _,tc:=range []struct{mode string;local bool;fail,calls string;ok bool}{
        {"remote",false,"","R",true},{"remote",true,"","",false},
        {"both",false,"","LR",true},{"both",false,"L","L",false},{"both",false,"R","LR",false},
        {"either",false,"R","R",false},{"either",true,"L","L",false},
        {"either",true,"","L",true},{"local",false,"","L",true},{"quorum",false,"","",false},
    }{
        d:=fixture();d.Mode=tc.mode
        calls:=""
        m:=Manager{Host:"builder",Local:func(context.Context,Peer,Device)error{
            calls+="L";if tc.fail=="L"{return denied};return nil
        },Remote:func(_ context.Context,_ context.CancelFunc,target api.Target)error{
            calls+="R"
            if target.Address!=d.Address()||target.Actor!="uid=1001 pid=123"||target.Device!=d.ID||target.Revision!="1"||target.Host!="builder"{t.Fatal("unbound ticket")}
            if tc.fail=="R"{return denied};return nil
        }}
        ctx,cancel:=context.WithCancel(context.Background())
        if m.authorize(ctx,cancel,Peer{UID:1002},d,tc.local)==nil{t.Fatal("wrong UID")}
        err:=m.authorize(ctx,cancel,Peer{UID:d.UID,PID:123},d,tc.local)
        cancel()
        if (err==nil)!=tc.ok||calls!=tc.calls{t.Fatalf("%+v calls=%s err=%v",tc,calls,err)}
    }
}

// Synthetic SSH server on loopback. No system SSH config or saved devices.
func TestTerminalLease(t *testing.T){
    for _,event:=range []string{"revoke","denied","wrong-key","client-close","wrong-uid","wrong-target","missing-secret","revoked-before-auth"}{
        t.Run(event,func(t *testing.T){
            ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
            l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)}
            defer l.Close()
            _,key,_:=ed25519.GenerateKey(rand.Reader)
            signer,_:=ssh.NewSignerFromKey(key)
            cfg:=&ssh.ServerConfig{PasswordCallback:func(c ssh.ConnMetadata,b []byte)(*ssh.Permissions,error){
                if c.User()!="test"||string(b)!="fixture-only"{return nil,denied}
                return nil,nil
            }}
            cfg.AddHostKey(signer)
            closed:=make(chan struct{})
            go func(){
                defer close(closed)
                raw,e:=l.Accept();if e!=nil{return};defer raw.Close()
                raw.SetDeadline(time.Now().Add(5*time.Second))
                conn,ch,req,e:=ssh.NewServerConn(raw,cfg);if e!=nil{return}
                defer conn.Close()
                go ssh.DiscardRequests(req)
                for c:=range ch{
                    channel,requests,e:=c.Accept();if e!=nil{return}
                    for q:=range requests{
                        q.Reply(q.Type=="pty-req"||q.Type=="shell",nil)
                        if q.Type=="shell"{channel.Write([]byte("welcome\n"));io.Copy(channel,channel)}
                    }
                }
            }()
            d:=fixture();d.Port=l.Addr().(*net.TCPAddr).Port
            if event!="wrong-key"{d.Fingerprint=ssh.FingerprintSHA256(signer.PublicKey())}
            var reads atomic.Int32
            revoke:=make(chan context.CancelFunc,1)
            m:=Manager{Host:"builder",Devices:[]Device{d},Remote:func(_ context.Context,end context.CancelFunc,_ api.Target)error{
                if event=="revoked-before-auth"{end();return nil}
                if event=="denied"{return denied}
                revoke<-end;return nil
            },Secret:func(id string)([]byte,error){
                reads.Add(1);if id!=d.ID||event=="missing-secret"{return nil,denied};return []byte("fixture-only"),nil
            }}
            c,s:=net.Pipe();defer c.Close()
            c.SetDeadline(time.Now().Add(4*time.Second))
            peer:=Peer{UID:d.UID,PID:123}
            if event=="wrong-uid"{peer.UID++}
            if event=="wrong-target"{d.User="other"}
            go m.Serve(ctx,s,peer)
            enc:=json.NewEncoder(c)
            if err=enc.Encode(Request{d.Endpoint,false,80,24,false});err!=nil{t.Fatal(err)}
            reader:=bufio.NewReader(c)
            expect:=func(want string){
                line,e:=reader.ReadString('\n')
                if e!=nil||line!=want+"\n"{t.Fatalf("want %q got %q %v",want,line,e)}
            }
            if strings.HasPrefix(event,"wrong-")&&event!="wrong-key"{expect("unknown")}else{expect("remote")}
            switch event{
            case "revoked-before-auth":
                if _,err:=io.ReadAll(reader);err!=nil{t.Fatal(err)}
            case "missing-secret":
                expect("failed")
                if reads.Load()!=1{t.Fatal("unexpected lookup count")}
                return
            case "denied":expect("denied")
            case "wrong-key":expect("failed")
            case "revoke","client-close":
                expect("ok");expect("welcome")
                if err=enc.Encode(frame{Data:[]byte("echo\n")});err!=nil{t.Fatal(err)}
                expect("echo")
                if reads.Load()!=1{t.Fatal("unexpected credential access")}
                if event=="revoke"{
                    (<-revoke)()
                    if _,err=reader.ReadByte();err!=io.EOF{t.Fatal("client not disconnected",err)}
                }else{c.Close()}
                select{case <-closed:case <-time.After(time.Second):t.Fatal("SSH connection survived lease")}
                return
            }
            if reads.Load()!=0{t.Fatal("secret read on failure")}
        })
    }
}
