package database

import (
    "context"
    "errors"
    "os/exec"
    "time"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)
func TestMySQLDeviceNameUsesOnlyMatchingProfile(t *testing.T){
    a:=store.Account{ID:"account",Provider:"mysql",Name:"account label",User:"reader",Host:"db.example.test",Port:3306}
    p:=janus.Profile{ID:"db",Name:"测试库 · A",Platform:"database",Type:"mysql",AccountID:a.ID,User:a.User,Host:a.Host,Port:a.Port}
    if mysqlDeviceName(a,p)!=p.Name{t.Fatal("missing device name")}
    binding:=Binding(p);p.Name="renamed"
    if mysqlDeviceName(a,p)!=p.Name||binding!=Binding(p){t.Fatal("rename changed the connection binding")}
    for _,change:=range []func(*janus.Profile){
        func(q *janus.Profile){q.ID=""},
        func(q *janus.Profile){q.Name="   "},
        func(q *janus.Profile){q.Name="test\nnotice"},
        func(q *janus.Profile){q.AccountID="other"},
        func(q *janus.Profile){q.Host="other.example.test"},
        func(q *janus.Profile){q.Port++},
        func(q *janus.Profile){q.User="other"},
        func(q *janus.Profile){q.Type="sqlite"},
    }{
        q:=p;change(&q);if mysqlDeviceName(a,q)!=""{t.Fatal("unbound or invalid label accepted",q)}
    }
    if mysqlDeviceName(a,janus.Profile{})!=""{t.Fatal("new device must show the address")}
}
func TestCredentialFailureClassification(t *testing.T){
    cancelled:=exec.Command("/bin/sh","-c","exit 2").Run()
    cases:=[]struct{ctx,read,wait error;diagnostic,want string}{
        {context.DeadlineExceeded,nil,nil,"","APPROVAL_TIMEOUT"},
        {nil,nil,cancelled,"","APPROVAL_NOT_COMPLETED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR caller_validation -67050","CALLER_VALIDATION_FAILED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR terminal_input","TERMINAL_INPUT"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR password_mismatch","PASSWORD_MISMATCH"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR input_timeout","INPUT_TIMEOUT"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR input_cancelled","INPUT_CANCELLED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR invalid_input","INVALID_INPUT"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR input_unavailable","INPUT_UNAVAILABLE"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_locked","KEYCHAIN_LOCKED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_unlock_cancelled","KEYCHAIN_UNLOCK_CANCELLED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_unlock_failed","KEYCHAIN_UNLOCK_FAILED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_interaction_required -25308","KEYCHAIN_INTERACTION_REQUIRED]; macOS status -25308"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_auth_denied -25293","KEYCHAIN_AUTH_DENIED]; macOS status -25293"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_unlock_failed private","KEYCHAIN_UNLOCK_FAILED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR keychain_unlock_timeout","KEYCHAIN_UNLOCK_TIMEOUT"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR item_delete -25293","KEYCHAIN_DELETE_FAILED"},
        {nil,nil,errors.New("private error"),"private stderr username password","NATIVE_CREDENTIAL_FAILED"},
    }
    for _,c:=range cases{got:=credentialOperationError(c.ctx,c.read,c.wait,c.diagnostic).Error();if !strings.Contains(got,c.want)||strings.Contains(got,"private"){t.Fatal("unsafe or unclassified native failure",got)}}
    var d credentialDiagnostic;payload:=[]byte(strings.Repeat("x",5000));if n,err:=d.Write(payload);err!=nil||n!=len(payload)||d.Len()!=4096{t.Fatal("diagnostic not bounded")}
}

func TestTerminalEnrollmentAcknowledgesOnlyVerifiedLogin(t *testing.T){
    for _,ok:=range []bool{false,true}{
        ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
        // A fixture replaces the signed helper and expects exactly one
        // positive decision on fd 3 or EOF on failure.
        cmd:=exec.CommandContext(ctx,"/bin/sh","-c","printf fixture; exec 1>&-; value=$(od -An -tu1 <&3); test \"$value\" -eq 1")
        rejected:=errors.New("rejected by fixture")
        called:=false
        secret,err:=runCredentialHelper(ctx,cancel,cmd,"enroll",true,func(b []byte)error{
            called=true
            if string(b)!="fixture"{t.Fatal("wrong candidate")}
            if ok{return nil}
            return rejected
        })
        cancel()
        if !called||cmd.ProcessState==nil||cmd.ProcessState.Success()!=ok{t.Fatal("unexpected enrollment decision",ok,err)}
        if ok&&(err!=nil||len(secret)==0)||!ok&&(err!=rejected||len(secret)!=0){t.Fatal("unexpected result",ok,err)}
    }
}
