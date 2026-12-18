package upgrade

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"
)

// Even read-only brew commands may refresh the global package index.
func brewCommand(ctx context.Context,brew string,args ...string)*exec.Cmd{
    cmd:=exec.CommandContext(ctx,brew,args...)
    cmd.Env=append(os.Environ(),"HOMEBREW_NO_AUTO_UPDATE=1","HOMEBREW_NO_INSTALL_FROM_API=1",
        "HOMEBREW_NO_INSTALL_CLEANUP=1","HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1")
    cmd.WaitDelay=2*time.Second
    return cmd
}

func commandError(ctx context.Context,err error)error{
    if errors.Is(ctx.Err(),context.DeadlineExceeded)||errors.Is(err,context.DeadlineExceeded){return fmt.Errorf("timed out: %w",context.DeadlineExceeded)}
    if ctx.Err()!=nil{return ctx.Err()}
    return err
}

func brewVersion(ctx context.Context,t target,output func(*exec.Cmd)([]byte,error))(string,error){
    ctx,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
    raw,err:=output(brewCommand(ctx,t.brew,"info","--json=v2","--formula",t.formula))
    if err!=nil{return "",fmt.Errorf("Homebrew Formula lookup failed for %s: %w",t.formula,commandError(ctx,err))}
    var data struct{Formulae []struct{
        FullName string `json:"full_name"`
        Versions struct{Stable string `json:"stable"`} `json:"versions"`
    } `json:"formulae"`}
    if json.Unmarshal(raw,&data)!=nil||len(data.Formulae)!=1||data.Formulae[0].FullName!=t.formula{
        return "",fmt.Errorf("Homebrew Formula metadata does not identify %s",t.formula)
    }
    v:=data.Formulae[0].Versions.Stable
    if _,err:=parse(v);err!=nil{return "",fmt.Errorf("Homebrew Formula version: %w",err)}
    return strings.TrimPrefix(v,"v"),nil
}

var tappedJanus=regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[a-zA-Z0-9][a-zA-Z0-9_.-]*/janus$`)

func checkFormula(ctx context.Context,t target,next string,output func(*exec.Cmd)([]byte,error),out io.Writer)error{
    if !tappedJanus.MatchString(t.formula){return errors.New("ambiguous Homebrew ownership: expected a fully qualified Janus Formula")}
    tap:=strings.TrimSuffix(t.formula,"/janus")
    fmt.Fprintf(out,"==> Checking local Homebrew Formula %s...\n",t.formula)
    available,err:=brewVersion(ctx,t,output);if err!=nil{return err}
    n,err:=Compare(available,next);if err!=nil{return err}
    if n<0{
        fmt.Fprintf(out,"==> Updating Homebrew tap %s only (timeout 45s)...\n",tap)
        if err:=refreshTap(ctx,t.brew,tap,output);err!=nil{return fmt.Errorf("Homebrew tap refresh failed for %s: %w",tap,err)}
        available,err=brewVersion(ctx,t,output);if err!=nil{return err}
    }
    if available!=next{return fmt.Errorf("Homebrew Formula %s has v%s, expected GitHub release v%s",t.formula,available,next)}
    return nil
}

func refreshTap(ctx context.Context,brew,tap string,output func(*exec.Cmd)([]byte,error))error{
    ctx,stop:=signal.NotifyContext(ctx,os.Interrupt,syscall.SIGTERM);defer stop()
    ctx,cancel:=context.WithTimeout(ctx,45*time.Second);defer cancel()
    raw,err:=output(brewCommand(ctx,brew,"--repo",tap))
    if err!=nil{return fmt.Errorf("locate tap: %w",commandError(ctx,err))}
    dir:=strings.TrimSpace(string(raw))
    if !filepath.IsAbs(dir){return errors.New("invalid tap path")}
    if _,err:=os.Stat(filepath.Join(dir,".git"));err!=nil{return errors.New("tap is not a local Git checkout")}
    git:=func(args ...string)([]byte,error){
        cmd:=exec.CommandContext(ctx,"git",args...)
        cmd.Dir=dir
        // An upgrade launched from a Git hook must not operate on the caller's repository.
        for _,entry:=range cmd.Environ(){
            key,_,_:=strings.Cut(entry,"=")
            switch key{
            case "GIT_DIR","GIT_WORK_TREE","GIT_COMMON_DIR","GIT_INDEX_FILE","GIT_OBJECT_DIRECTORY","GIT_ALTERNATE_OBJECT_DIRECTORIES":
                continue
            }
            cmd.Env=append(cmd.Env,entry)
        }
        cmd.Env=append(cmd.Env,"GIT_TERMINAL_PROMPT=0","GIT_ALLOW_PROTOCOL=https","LC_ALL=C")
        cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
        cmd.Cancel=func()error{return syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)}
        cmd.WaitDelay=2*time.Second
        return output(cmd)
    }
    status,err:=git("status","--porcelain=v1","--branch","--untracked-files=normal")
    if err!=nil{return fmt.Errorf("inspect checkout: %w",commandError(ctx,err))}
    line:=strings.TrimSuffix(string(status),"\n")
    if strings.Contains(line,"\n"){return errors.New("tap has local changes, leaving them untouched")}
    branch,upstream,ok:=strings.Cut(strings.TrimPrefix(line,"## "),"...")
    if !ok||branch==""||strings.HasPrefix(branch,"-")||strings.SplitN(upstream," ",2)[0]!="origin/"+branch{
        return errors.New("tap must be on a branch tracking the same branch on origin")
    }
    _,err=git("pull","--ff-only","--no-rebase","--no-autostash","--no-tags","--no-recurse-submodules","origin",branch)
    if err!=nil{return fmt.Errorf("HTTPS fast-forward from origin failed: %w",tapPullError(commandError(ctx,err)))}
    return nil
}

// Git diagnostics can contain authenticated URLs. Only report known causes.
func tapPullError(err error)error{
    var exit *exec.ExitError
    if !errors.As(err,&exit){return err}
    text:=strings.ToLower(string(exit.Stderr))
    switch{
    case strings.Contains(text,"not possible to fast-forward"):return errors.New("tap history has diverged")
    case strings.Contains(text,"not allowed"):return errors.New("check that the tap origin uses HTTPS")
    case strings.Contains(text,"could not resolve"):return errors.New("name resolution failed for the tap origin or proxy")
    case strings.Contains(text,"timed out"):return errors.New("connection timed out")
    case strings.Contains(text,"failed to connect"):return errors.New("could not connect to the tap origin")
    case strings.Contains(text,"certificate"):return errors.New("TLS certificate error")
    case strings.Contains(text,"authentication failed"),strings.Contains(text,"terminal prompts disabled"):return errors.New("Git authentication required")
    case strings.Contains(text,"early eof"),strings.Contains(text,"connection reset"):return errors.New("connection interrupted")
    }
    return err
}
