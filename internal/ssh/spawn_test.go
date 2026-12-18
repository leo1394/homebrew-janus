package ssh

import (
    "reflect"
    "bytes"
    "context"
    "errors"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)
func TestSSHArgumentNormalization(t *testing.T){
    for _,tc:=range []struct{in,want []string}{
        {[]string{"user@host","-p","3233"},[]string{"-p","3233","user@host"}},
        {[]string{"-p","3233","user@host","echo","hello world"},[]string{"-p","3233","user@host","echo","hello world"}},
        {[]string{"-L","8080:localhost:80","user@host"},[]string{"-L","8080:localhost:80","user@host"}},
    }{if got:=normalize(tc.in);!reflect.DeepEqual(got,tc.want){t.Fatal(got,tc.want)}}
}
func TestResolvedSSHProfile(t *testing.T){
    p,err:=resolvedProfile("host alias\nuser builder\nhostname 192.0.2.15\nport 3233\n");if err!=nil||p.User!="builder"||p.Port!=3233||p.Host!="192.0.2.15"{t.Fatal(p,err)}
}
func TestConfigQueryDoesNotRequestTTY(t *testing.T){
    cmd:=exec.Command("/usr/bin/ssh","-G","-T","fixture@127.0.0.1")
    var stderr bytes.Buffer;cmd.Stderr=&stderr
    if _,err:=cmd.Output();err!=nil{t.Fatal(err,stderr.String())}
    if strings.Contains(stderr.String(),"Pseudo-terminal"){t.Fatal(stderr.String())}
}

func TestSSHSpawnRegistration(t *testing.T){
    for _,mode:=range []string{"denied","no-socket","check-failed","cancelled","conflict","success"}{t.Run(mode,func(t *testing.T){
        r,original:=fixture(t)
        ctx,cancel:=context.WithCancel(context.Background());defer cancel()
        path:=filepath.Join(r.Store.Root,"devices.json")
        before,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
        unchanged:=func(){
            t.Helper()
            data,err:=os.ReadFile(path);if err!=nil||!bytes.Equal(data,before){t.Fatal("changed registry before successful authentication",err)}
        }
        var control,otherID string
        starts,stops,attached:=0,0,0
        r.Run=func(ctx context.Context,args,env []string,terminal bool)error{
            switch{
            case terminal:
                attached++
                rows,err:=r.Store.List()
                if err!=nil||len(rows)!=2||r.path(rows[1])!=control||args[1]!=control{t.Fatal("attachment lost registered master",err)}
                return nil
            case env!=nil:
                unchanged();starts++
                if mode=="denied"{return errors.New("authentication failed")}
                if mode=="no-socket"{return nil}
                control=args[1]
                l,err:=net.Listen("unix",control);if err!=nil{t.Fatal(err)}
                t.Cleanup(func(){l.Close()})
            case strings.Contains(strings.Join(args," "),"-O stop"):
                stops++
                if args[3]!=control||ctx.Err()!=nil{t.Fatal("cleanup must target only the pending master")}
            case strings.Contains(strings.Join(args," "),"-O check"):
                if attached>0{return nil}
                unchanged()
                switch mode{
                case "check-failed":return errors.New("master not ready")
                case "cancelled":cancel()
                case "conflict":
                    other,_,err:=r.Store.Add("bob","db.example",2222);if err!=nil{t.Fatal(err)}
                    otherID=other.ID
                }
            default:t.Fatal("unexpected SSH operation")
            }
            return nil
        }
        spawn:=func()error{return r.Spawn(ctx,[]string{"-F","/dev/null","-p","2222","bob@db.example"})}
        err=spawn()
        if starts!=1{t.Fatal("unexpected master count",starts,err)}
        if mode=="success"{
            if err!=nil{t.Fatal(err)}
            if err=spawn();err!=nil||starts!=1||attached!=2||stops!=0{t.Fatal("saved master not reused",err)}
        }else{
            if err==nil||attached!=0{t.Fatal("failed spawn attached a session")}
            if mode!="conflict"{unchanged()}
            if control!=""&&stops!=1{t.Fatal("pending master not stopped")}
        }
        rows,err:=r.Store.List();if err!=nil||rows[0]!=original{t.Fatal("original device changed",err)}
        if mode=="conflict"&&(len(rows)!=2||rows[1].ID!=otherID){t.Fatal("overwrote concurrent registration")}
    })}
}

func TestSSHSpawnRetryPreservesSavedDevice(t *testing.T){
    r,p:=fixture(t)
    if err:=r.Store.Rename(p.ID,"Production");err!=nil{t.Fatal(err)}
    r.Run=func(_ context.Context,_ []string,env []string,terminal bool)error{
        if terminal||!strings.Contains(strings.Join(env,"\n"),"JANUS_SSH_DEVICE_NAME=Production"){t.Fatal("lost existing device name")}
        return errors.New("authentication failed")
    }
    if err:=r.Spawn(context.Background(),[]string{"-F","/dev/null","alice@example.com"});err==nil{t.Fatal("expected failure")}
    p.Name="Production"
    rows,err:=r.Store.List();if err!=nil||len(rows)!=1||rows[0]!=p{t.Fatal("failed retry changed saved device",err)}
}
