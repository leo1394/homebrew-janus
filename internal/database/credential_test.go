package database

import (
    "context"
    "errors"
    "os/exec"
    "strings"
    "testing"
)
func TestCredentialFailureClassification(t *testing.T){
    cancelled:=exec.Command("/bin/sh","-c","exit 2").Run()
    cases:=[]struct{ctx,read,wait error;diagnostic,want string}{
        {context.DeadlineExceeded,nil,nil,"","APPROVAL_TIMEOUT"},
        {nil,nil,cancelled,"","APPROVAL_NOT_COMPLETED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR caller_validation -67050","CALLER_VALIDATION_FAILED"},
        {nil,nil,errors.New("private error"),"JANUS_CREDENTIAL_ERROR item_delete -25293","KEYCHAIN_DELETE_FAILED"},
        {nil,nil,errors.New("private error"),"private stderr username password","NATIVE_CREDENTIAL_FAILED"},
    }
    for _,c:=range cases{got:=credentialOperationError(c.ctx,c.read,c.wait,c.diagnostic).Error();if !strings.Contains(got,c.want)||strings.Contains(got,"private"){t.Fatal("unsafe or unclassified native failure",got)}}
    var d credentialDiagnostic;payload:=[]byte(strings.Repeat("x",5000));if n,err:=d.Write(payload);err!=nil||n!=len(payload)||d.Len()!=4096{t.Fatal("diagnostic not bounded")}
}
