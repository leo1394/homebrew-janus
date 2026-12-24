package database

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "time"
    "strconv"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

// Allow the native login Keychain prompt its own time before password entry or approval.
const keychainUnlockBudget=60*time.Second

func HelperPath()(string,error){
    executable,err:=os.Executable();if err!=nil{return "",err};executable,err=filepath.EvalSymlinks(executable);if err!=nil{return "",err}
    helper:=filepath.Join(filepath.Dir(filepath.Dir(executable)),"libexec","janus-keychain")
    info,err:=os.Stat(helper);if err!=nil||info.Mode().Perm()&0111==0{return "",errors.New("native Keychain helper is unavailable; rebuild or reinstall Janus")};return helper,nil
}

// This request contains public endpoint metadata only. A missing helper,
// dismissed dialog, timeout or unexpected reply never grants an exception.
func confirmTransport(ctx context.Context,a store.Account,target Target,fingerprint string,saved janus.Profile)trustDecision{
    if a.Provider!="mysql"&&a.Provider!="postgresql"||a.Provider!=target.Provider||a.User!=target.User||a.Port!=target.Port||a.Host!=target.Host{return ""}
    helper,err:=HelperPath();if err!=nil{return ""}
    id:=a.CredentialID;if id==""{id=a.ID}
    input:=credentialinput.Mode(ctx)
    if input==credentialinput.Unavailable{return ""}
    fields:=map[string]string{"input":input,"operation":"transport","provider":a.Provider,"accountId":id,"user":a.User,"host":a.Host,"port":strconv.Itoa(a.Port),"tlsMode":"auto","fingerprint":fingerprint,"previousFingerprint":target.TLSPin,"deviceName":mysqlDeviceName(a,saved)}
    if a.Provider=="postgresql"{fields["targetDatabase"]=target.Database}
    request,err:=json.Marshal(fields)
    if err!=nil{return ""}
    bounded,cancel:=context.WithTimeout(ctx,180*time.Second);defer cancel()
    cmd:=exec.CommandContext(bounded,helper,"--database-credential")
    cmd.Stdin=bytes.NewReader(request)
    if input==credentialinput.TTY{interruptible(cmd)}
    reply,err:=cmd.Output();if err!=nil||bounded.Err()!=nil{return ""}
    switch trustDecision(reply){case trustOnce:return trustOnce;case trustRemember:return trustRemember}
    return ""
}

// Only the selected saved profile can label a prompt. Account names are not device names.
func mysqlDeviceName(a store.Account,p janus.Profile)string{
    if a.Provider!=p.Type||!p.IsNetworkDatabase()||p.ID==""||p.AccountID==""||p.AccountID!=a.ID||p.Host!=a.Host||p.User!=a.User||p.Port!=a.Port||store.ValidateDeviceName(p.Name)!=nil{return ""}
    return p.Name
}
func DatabasePassword(ctx context.Context,a store.Account,namespace string,enroll bool,saved janus.Profile,tlsMode ...string)([]byte,error){
    operation:="read";if enroll{operation="enroll"}
    return credentialOperationWithDisplay(ctx,a,namespace,operation,"",mysqlDeviceName(a,saved),saved.Database,saved.ID,nil,tlsMode...)
}

// Password is owner-process-only. It never accepts a caller-selected helper path.
// The helper independently verifies the exact live signed parent and output pipe.
func Password(ctx context.Context,a store.Account,namespace string,enroll bool,tlsMode ...string)([]byte,error){
    operation:="read";if enroll{operation="enroll"}
    return credentialOperation(ctx,a,namespace,operation,tlsMode...)
}
func ConfirmWebsite(ctx context.Context,a store.Account,namespace string)error{_,err:=credentialOperation(ctx,a,namespace,"confirm");return err}
func DeleteCredential(ctx context.Context,a store.Account,namespace string)error{secret,err:=credentialOperation(ctx,a,namespace,"delete");for i:=range secret{secret[i]=0};return err}
func WebsitePassword(ctx context.Context,a store.Account,namespace,browser string,enroll bool)([]byte,error){
    operation:="read";if enroll{operation="enroll"};return credentialOperationWithDisplay(ctx,a,namespace,operation,browser,"","","",nil)
}
func credentialOperation(ctx context.Context,a store.Account,namespace,operation string,tlsMode ...string)([]byte,error){return credentialOperationWithDisplay(ctx,a,namespace,operation,"","","","",nil,tlsMode...)}
// Enroll verifies the binding before the caller selects a new account. A
// terminal helper also waits for this result before writing to Keychain.
func Enroll(ctx context.Context,a store.Account,namespace string,saved janus.Profile,verify func([]byte)error,tlsMode ...string)error{
    if verify==nil||a.Provider=="website"{return errors.New("invalid credential verification")}
    secret,err:=credentialOperationWithDisplay(ctx,a,namespace,"enroll","",mysqlDeviceName(a,saved),saved.Database,saved.ID,verify,tlsMode...)
    clear(secret)
    return err
}

func credentialOperationWithDisplay(ctx context.Context,a store.Account,namespace,operation,browser,deviceName,targetDatabase,deviceID string,verify func([]byte)error,tlsMode ...string)([]byte,error){
    helper,err:=HelperPath();if err!=nil{return nil,err}
    credentialID:=a.CredentialID;if credentialID==""{credentialID=a.ID}
    mode:="verify";if len(tlsMode)>0&&tlsMode[0]!=""{mode=tlsMode[0]}
    scope,task,idle:="","","";if len(tlsMode)>3{scope=tlsMode[1];task=tlsMode[2];idle=tlsMode[3]}
    access:="";if len(tlsMode)>4{access=tlsMode[4]}
    candidate:="";if a.Provider=="website"&&operation=="delete"{candidate=a.CandidateCredentialID}
    fields:=map[string]string{"sqlAccess":access,"sqlDatabase":scope,"sqlTask":task,"sqlIdleMinutes":idle,"candidateAccountId":candidate,"accountId":credentialID,"host":a.Host,"user":a.User,"port":strconv.Itoa(a.Port),"operation":operation,"namespace":namespace,"tlsMode":mode,"provider":a.Provider,"environment":a.Environment,"websiteOrigin":a.WebsiteOrigin,"browser":browser}
    if a.Provider!="website"&&operation!="delete"{
        fields["input"]=credentialinput.Mode(ctx)
        if operation=="enroll"&&fields["input"]==credentialinput.Unavailable{return nil,credentialinput.ErrUnavailable}
    }
    if deviceName!=""{fields["deviceName"]=deviceName}
    if deviceName!=""&&(a.Provider=="mysql"||a.Provider=="postgresql")&&operation=="read"&&scope==""&&access==""{fields["deviceID"]=deviceID}
    if a.Provider=="postgresql"&&targetDatabase!=""{fields["targetDatabase"]=targetDatabase}
    if a.Provider==store.IAMProvider{
        if !a.ValidIAMBinding()||a.IAMNeedsRotation&&operation!="delete"{return nil,errors.New("IAM credential requires a verified rotation")}
        fields["iamNamespace"]=a.IAMNamespace
        if a.IAMNeedsRotation{fields["legacyIAMDelete"]="1"}
    }
    request,err:=json.Marshal(fields);if err!=nil{return nil,err}
    timeout:=190*time.Second
    direct:=operation=="read"&&(a.Provider=="mysql"||a.Provider=="postgresql")&&scope==""&&access==""
    if (operation=="enroll"&&a.Provider!="website")||direct{timeout+=keychainUnlockBudget}
    terminalEnrollment:=fields["input"]==credentialinput.TTY&&operation=="enroll"
    if terminalEnrollment{
        if verify==nil{return nil,errors.New("terminal enrollment requires login verification")}
        timeout+=270*time.Second // Includes interactive TLS confirmation.
    }
    bounded,cancel:=context.WithTimeout(ctx,timeout);defer cancel()
    cmd:=exec.CommandContext(bounded,helper,"--database-credential");cmd.Stdin=bytes.NewReader(request)
    if fields["input"]==credentialinput.TTY{interruptible(cmd)}
    return runCredentialHelper(bounded,cancel,cmd,operation,terminalEnrollment,verify)
}

func runCredentialHelper(bounded context.Context,cancel context.CancelFunc,cmd *exec.Cmd,operation string,terminalEnrollment bool,verify func([]byte)error)([]byte,error){
    var decision *os.File
    if terminalEnrollment{
        reader,writer,e:=os.Pipe();if e!=nil{return nil,e}
        defer reader.Close();defer writer.Close()
        cmd.ExtraFiles=[]*os.File{reader}
        decision=writer
    }
    // Retain only a bounded in-memory diagnostic, and return allowlisted codes.
    // Never forward raw native stderr or credential bytes.
    var diagnostic credentialDiagnostic
    cmd.Stderr=&diagnostic
    pipe,err:=cmd.StdoutPipe();if err!=nil{return nil,errors.New("cannot create private credential channel")}
    if err:=cmd.Start();err!=nil{return nil,errors.New("cannot start native credential approval")}
    if decision!=nil{cmd.ExtraFiles[0].Close()}
    secret,readErr:=io.ReadAll(io.LimitReader(pipe,16385));if len(secret)>16384{cancel()}
    var verificationErr error
    if decision!=nil{
        if readErr==nil&&len(secret)>0&&len(secret)<=16384&&bounded.Err()==nil{
            verificationErr=verify(secret)
            if verificationErr==nil&&bounded.Err()==nil{_,readErr=decision.Write([]byte{1})}
        }
        decision.Close()
    }
    waitErr:=cmd.Wait()
    if verificationErr!=nil{clear(secret);return nil,verificationErr}
    if readErr!=nil||waitErr!=nil||len(secret)>16384||operation!="delete"&&operation!="confirm"&&len(secret)==0{for i:=range secret{secret[i]=0};return nil,credentialOperationError(bounded.Err(),readErr,waitErr,diagnostic.String())}
    if verify!=nil&&decision==nil{
        if err:=verify(secret);err!=nil{clear(secret);return nil,err}
    }
    return secret,nil
}

// Give a terminal reader time to restore the line discipline on cancellation.
func interruptible(cmd *exec.Cmd){
    cmd.Cancel=func()error{return cmd.Process.Signal(os.Interrupt)}
    cmd.WaitDelay=2*time.Second
}

type credentialDiagnostic struct{bytes.Buffer}
func(b *credentialDiagnostic)Write(p []byte)(int,error){n:=len(p);remaining:=4096-b.Len();if remaining>0{if len(p)>remaining{p=p[:remaining]};_,_=b.Buffer.Write(p)};return n,nil}
func credentialOperationError(contextErr,readErr,waitErr error,diagnostic string)error{
    if errors.Is(contextErr,context.DeadlineExceeded){return errors.New("native credential approval timed out; retry and complete the system verification promptly [APPROVAL_TIMEOUT]")}
    if contextErr!=nil{return errors.New("native credential operation interrupted; retry when ready [OPERATION_CANCELLED]")}
    var exit *exec.ExitError
    if errors.As(waitErr,&exit)&&exit.ExitCode()==2{return errors.New("native authorization was not completed (cancelled, denied or unavailable); retry and complete the system verification [APPROVAL_NOT_COMPLETED]")}
    for _,line:=range strings.Split(diagnostic,"\n"){
        fields:=strings.Fields(line);if len(fields)<2||len(fields)>3||fields[0]!="JANUS_CREDENTIAL_ERROR"{continue}
        status:="";if len(fields)==3{if n,err:=strconv.ParseInt(fields[2],10,32);err==nil{status="; macOS status "+strconv.FormatInt(n,10)}}
        switch fields[1]{
        case "keychain_locked":return connectionFailure("login Keychain is locked; unlock it on the Mac before retrying [KEYCHAIN_LOCKED]")
        case "keychain_unlock_cancelled":return connectionFailure("login Keychain unlock cancelled [KEYCHAIN_UNLOCK_CANCELLED]")
        case "keychain_unlock_timeout":return connectionFailure("login Keychain unlock timed out [KEYCHAIN_UNLOCK_TIMEOUT]")
        case "keychain_interaction_required":return connectionFailure("macOS requires interaction to unlock the login Keychain [KEYCHAIN_INTERACTION_REQUIRED]"+status)
        case "keychain_auth_denied":return connectionFailure("macOS denied login Keychain authentication [KEYCHAIN_AUTH_DENIED]"+status)
        case "keychain_unlock_failed":return connectionFailure("macOS could not unlock the login Keychain [KEYCHAIN_UNLOCK_FAILED]"+status)
        case "password_mismatch":return connectionFailure("the two passwords did not match [PASSWORD_MISMATCH]")
        case "input_timeout":return connectionFailure("terminal input timed out [INPUT_TIMEOUT]")
        case "input_cancelled":return connectionFailure("terminal input cancelled [INPUT_CANCELLED]")
        case "invalid_input":return connectionFailure("invalid or oversized terminal input [INVALID_INPUT]")
        case "input_unavailable":return connectionFailure("foreground terminal unavailable [INPUT_UNAVAILABLE]")
        case "terminal_input":return connectionFailure("terminal input cancelled, invalid, timed out or did not match [TERMINAL_INPUT]")
        case "caller_validation":return errors.New("native helper rejected caller identity/signature; rebuild and verify the CLI and helper together [CALLER_VALIDATION_FAILED]"+status)
        case "keychain_open":return errors.New("cannot open the login Keychain; check that it is available and unlocked [KEYCHAIN_OPEN_FAILED]"+status)
        case "item_lookup":return errors.New("cannot locate the selected Keychain item; check Keychain availability [KEYCHAIN_LOOKUP_FAILED]"+status)
        case "item_delete":return errors.New("macOS rejected deletion of the selected Keychain item; account metadata was not removed [KEYCHAIN_DELETE_FAILED]"+status)
        case "item_read":return errors.New("macOS rejected reading the selected Keychain item [KEYCHAIN_READ_FAILED]"+status)
        case "item_save":return errors.New("macOS rejected saving the Keychain item [KEYCHAIN_SAVE_FAILED]"+status)
        }
    }
    if strings.Contains(diagnostic,"janus-keychain: invalid "){return errors.New("native helper rejected credential metadata; check CLI/helper compatibility [INVALID_CREDENTIAL_REQUEST]")}
    if readErr!=nil{return errors.New("native credential channel failed; no credential was returned [CREDENTIAL_CHANNEL_FAILED]")}
    return errors.New("native credential operation failed; account metadata was not removed [NATIVE_CREDENTIAL_FAILED]")
}
