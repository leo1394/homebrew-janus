package upgrade

import (
    "bufio"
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
    "runtime"
    "strconv"
    "strings"
    "syscall"
    "time"

    "github.com/spf13/cobra"
    "golang.org/x/term"
    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
)

type version [3]uint64
var semver = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
func parse(value string)(version,error){
    parts:=semver.FindStringSubmatch(value);if parts==nil{return version{},fmt.Errorf("not a stable release version: %q",value)}
    var v version
    for i:=range v{n,err:=strconv.ParseUint(parts[i+1],10,64);if err!=nil{return v,err};v[i]=n};return v,nil
}
// Compare orders two stable release versions.
func Compare(current,latest string)(int,error){
    a,err:=parse(current);if err!=nil{return 0,err};b,err:=parse(latest);if err!=nil{return 0,err}
    for i:=range a{if a[i]<b[i]{return -1,nil};if a[i]>b[i]{return 1,nil}};return 0,nil
}
type release struct{Tag string `json:"tag_name"`;Prerelease bool `json:"prerelease"`;Draft bool `json:"draft"`}
func latest(ctx context.Context,fetch func(context.Context,string)([]byte,error))([]byte,string,error){
    data,err:=fetch(ctx,download.LatestURL);if err!=nil{return nil,"",fmt.Errorf("release check failed: %w",err)}
    version,err:=stableVersion(data)
    return data,version,err
}
func stableVersion(data []byte)(string,error){
    var r release;if err:=json.Unmarshal(data,&r);err!=nil{return "",fmt.Errorf("invalid release metadata: %w",err)}
    if r.Prerelease||r.Draft{return "",errors.New("latest metadata is not an eligible stable release")};if _,err:=parse(r.Tag);err!=nil{return "",err};return strings.TrimPrefix(r.Tag,"v"),nil
}
func confirm(in io.Reader)bool{line,err:=bufio.NewReader(in).ReadString('\n');if err!=nil{return false};answer:=strings.ToLower(strings.TrimSpace(line));return answer=="y"||answer=="yes"}

type installation struct{Method string `json:"method"`;Prefix string `json:"prefix"`;Version string `json:"version"`;Repository string `json:"repository,omitempty"`}
type target struct{prefix,script,brew,formula string;adopt,ubuntu bool}
func ownership(executable string)(target,error){
    resolved,err:=filepath.EvalSymlinks(executable);if err!=nil{return target{},err}
    if runtime.GOOS=="linux"{return ubuntuTarget(resolved)}
    if strings.Contains(resolved,"/Cellar/") {
        brew,err:=exec.LookPath("brew");if err!=nil{return target{},errors.New("Homebrew executable unavailable; restore brew on PATH and rerun janus upgrade")}
        ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
        // Read the installed keg's receipt without resolving or adding a remote tap.
        cellar,err:=brewCommand(ctx,brew,"--cellar").Output();if err!=nil{return target{},fmt.Errorf("cannot determine Homebrew ownership: %w",commandError(ctx,err))}
        root,err:=filepath.EvalSymlinks(strings.TrimSpace(string(cellar)));if err!=nil{return target{},fmt.Errorf("cannot determine Homebrew ownership: %w",err)}
        keg:=filepath.Dir(filepath.Dir(resolved))
        if filepath.IsAbs(root)&&filepath.Dir(keg)==filepath.Join(root,"janus")&&resolved==filepath.Join(keg,"bin","janus"){
            f,err:=os.Open(filepath.Join(keg,"INSTALL_RECEIPT.json"));if err!=nil{return target{},fmt.Errorf("cannot determine Homebrew ownership: %w",err)}
            defer f.Close()
            if tap:=receiptTap(io.LimitReader(f,1<<20));officialTap(tap){return target{brew:brew,formula:tap+"/janus"},nil}
        }
        return target{},errors.New("ambiguous Homebrew ownership; upgrade using the owning package manager")
    }
    prefix:=filepath.Dir(filepath.Dir(resolved))
    data,err:=os.ReadFile(filepath.Join(prefix,"share","janus","install.json"));if err!=nil{
        if !os.IsNotExist(err){return target{},fmt.Errorf("read installation metadata: %w",err)}
        if err:=adoptionPath(resolved);err!=nil{return target{},err}
        return target{prefix:prefix,adopt:true},nil
    }
    var record installation
    if json.Unmarshal(data,&record)!=nil||record.Method!="standalone"||record.Prefix!=prefix||(record.Repository!=""&&record.Repository!=metadata.Repository)||resolved!=filepath.Join(prefix,"bin","janus"){return target{},errors.New("ambiguous installation ownership; reinstall explicitly")}
    script:=filepath.Join(prefix,"share","janus","install.sh")
    return target{prefix:prefix,script:script},nil
}
const ubuntuCLI="/usr/local/bin/janus"

type dependencies struct {
    elevate func(string,[]string,[]string)error
    plugins []Plugin
    version string
    fetch func(context.Context,string)([]byte,error)
    executable func()(string,error)
    owner func(string)(target,error)
    interactive func()bool
    run func(*exec.Cmd)error
    output func(*exec.Cmd)([]byte,error)
    lookPath func(string)(string,error)
    bottle func(context.Context,string,string,io.Writer)(string,func(),error)
    prepare func(context.Context,string,io.Writer)(string,func(),error)
}
func Command(plugins ...Plugin)*cobra.Command{
    d:=dependencies{plugins:plugins,version:metadata.Version,fetch:download.Metadata,executable:os.Executable,owner:ownership,interactive:func()bool{return term.IsTerminal(int(os.Stdin.Fd()))},run:func(c *exec.Cmd)error{return c.Run()},output:func(c *exec.Cmd)([]byte,error){return c.Output()},lookPath:exec.LookPath,prepare:prepareRelease,bottle:prepareBottle}
    if runtime.GOOS=="linux"&&os.Geteuid()!=0{d.elevate=syscall.Exec}
    return command(d)
}
func command(d dependencies)*cobra.Command{
    var yes bool
    cmd:=&cobra.Command{Use:"upgrade",Short:"Upgrade Janus Core and all installed plugins together.",Long:"Check GitHub's latest stable release over HTTPS. One confirmation (or --yes) covers Core and installed plugins. Missing plugins are never installed. Rerun to finish pending plugins even when Core is current. Finish active approval sessions first. On Ubuntu, Janus checks for updates first and requests administrator authorization in the same terminal only when an update is available. Homebrew installations use a verified release bottle without updating taps. Standalone installs use the checksum-verified target release and update helpers, manuals and completions together. Manually installed PREFIX/bin/janus binaries can initialize installer metadata after confirmation. Source builds require a manual rebuild. No implicit downgrade; non-interactive input never approves an update.",Args:cobra.NoArgs,Example:"  janus upgrade\n  janus upgrade --yes"}
    cmd.Flags().BoolVar(&yes,"yes",false,"Approve an available upgrade without an interactive prompt")
    cmd.RunE=func(cmd *cobra.Command,args []string)error{
        data,next,err:=latest(cmd.Context(),d.fetch);if err!=nil{return err}
        ordering,err:=Compare(d.version,next);if err!=nil{return fmt.Errorf("development build requires an explicit rebuild/install: %w",err)}
        if ordering>0{fmt.Fprintf(cmd.OutOrStdout(),"Installed janus v%s is newer than stable v%s; no downgrade performed.\n",d.version,next);return nil}
        plan,err:=pendingPlugins(d.plugins,next);if err!=nil{return err}
        if ordering==0&&len(plan)==0{fmt.Fprintf(cmd.OutOrStdout(),"Congrats! You're already on the latest version of janus (which is v%s)\n",next);return nil}
        executable,err:=d.executable();if err!=nil{return err}
        // Do read-only checks as the caller. Only the installed CLI may
        // continue via sudo. It rechecks the release and plugins as root and
        // owns the single confirmation, downloads and installation.
        if d.elevate!=nil{
            if executable!=ubuntuCLI{return errors.New("unsupported Ubuntu installation; expected provisioned /usr/local/bin/janus")}
            if !d.interactive(){return errors.New("update available; run janus upgrade in an interactive terminal for administrator authorization")}
            if err:=cmd.Context().Err();err!=nil{return err}
            fmt.Fprintf(cmd.ErrOrStderr(),"Janus v%s is available. Administrator authorization is required to continue.\n",next)
            args:=[]string{"/usr/bin/sudo","--",ubuntuCLI,"upgrade"}
            if yes{args=append(args,"--yes")}
            return d.elevate(args[0],args,os.Environ())
        }
        var destination target
        if ordering<0{
            destination,err=d.owner(executable);if err!=nil{return err}
            if err=describeCore(cmd,d,destination,next);err!=nil{return err}
        }else{fmt.Fprintf(cmd.OutOrStdout(),"Janus Core v%s is current.\n",next)}
        for _,p:=range plan{fmt.Fprintf(cmd.OutOrStdout(),"  %s: v%s -> v%s\n",p.Name,p.current,next)}
        if !yes {
            if !d.interactive(){return fmt.Errorf("update available; rerun interactively or use 'janus upgrade --yes'")}
            fmt.Fprint(cmd.OutOrStdout(),"==> Do you want to proceed with the upgrade? [y/N] ")
            if !confirm(cmd.InOrStdin()){fmt.Fprintln(cmd.OutOrStdout(),"Upgrade cancelled.");return nil}
        }
        for _,p:=range plan{
            if err=p.Prepare(cmd.Context(),data,next,cmd.ErrOrStderr());err!=nil{return fmt.Errorf("prepare %s: %w; installation unchanged",p.Name,err)}
        }
        verify:=executable
        if ordering<0{
            if err=installCore(cmd,d,destination,next,&verify);err!=nil{return err}
        }
        if err=syncPlugins(cmd,d,verify,plan,next);err!=nil{return err}
        if active,err:=d.lookPath("janus");err==nil{a,_:=filepath.EvalSymlinks(active);b,_:=filepath.EvalSymlinks(verify);if a!=b{return fmt.Errorf("v%s installed at %s, but PATH selects %s; update PATH before using the new version",next,verify,active)}}
        if ordering<0{fmt.Fprintf(cmd.OutOrStdout(),"Successfully upgraded janus from v%s to v%s.\n",d.version,next)}
        return nil
    }
    return cmd
}
func describeCore(cmd *cobra.Command,d dependencies,destination target,next string)error{
    if destination.brew!=""&&destination.formula!=janusTap+"/janus"&&destination.formula!=legacyJanusTap+"/janus"{return errors.New("ambiguous Homebrew ownership: expected an official Janus Formula")}
    fmt.Fprintf(cmd.OutOrStdout(),"v%s is out! You're currently on v%s.\n",next,d.version)
    if destination.ubuntu{fmt.Fprintf(cmd.OutOrStdout(),"Method: Ubuntu (Janus and installed services), target v%s\n",next);return nil}
    if destination.brew!=""{fmt.Fprintf(cmd.OutOrStdout(),"Method: Homebrew (%s), target v%s\n",destination.formula,next)}else{fmt.Fprintf(cmd.OutOrStdout(),"Method: standalone (%s), target v%s\n",destination.prefix,next);if destination.adopt{fmt.Fprintln(cmd.OutOrStdout(),"Initialize standalone installation metadata at this prefix.")}}
    return nil
}
func installCore(cmd *cobra.Command,d dependencies,destination target,next string,verify *string)error{
    var update *exec.Cmd
    installCtx:=cmd.Context()
    if destination.ubuntu{
        payload,cleanup,err:=d.prepare(cmd.Context(),next,cmd.ErrOrStderr());if err!=nil{return fmt.Errorf("prepare upgrade: %w; installation unchanged",err)}
        defer cleanup()
        return installUbuntu(cmd.Context(),payload,next)
    }
    if destination.brew!=""{
        bottle,cleanup,err:=d.bottle(cmd.Context(),next,strings.TrimSuffix(destination.formula,"/janus"),cmd.ErrOrStderr());if err!=nil{return fmt.Errorf("prepare Homebrew bottle: %w",err)};defer cleanup()
        interrupted,stop:=signal.NotifyContext(installCtx,os.Interrupt,syscall.SIGTERM);defer stop()
        var cancel context.CancelFunc
        installCtx,cancel=context.WithTimeout(interrupted,10*time.Minute);defer cancel()
        fmt.Fprintln(cmd.OutOrStdout(),"==> Installing the verified local bottle. Homebrew may download its package index if it is missing.")
        // brew install upgrades an existing linked keg from the local bottle.
        update=brewCommand(installCtx,destination.brew,"install","--formula",bottle)
        // A timeout must also stop children such as Git and curl.
        update.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
        update.Cancel=func()error{return syscall.Kill(-update.Process.Pid,syscall.SIGKILL)}
    }else{
        if d.prepare!=nil{
            payload,cleanup,err:=d.prepare(cmd.Context(),next,cmd.ErrOrStderr());if err!=nil{return fmt.Errorf("prepare upgrade: %w; installation unchanged",err)};defer cleanup()
            update=exec.CommandContext(cmd.Context(),"/bin/bash",filepath.Join(payload,"share","janus","install.sh"),"--local",payload,"--version",next,"--prefix",destination.prefix)
        }else{update=exec.CommandContext(cmd.Context(),"/bin/bash",destination.script,"--version",next,"--prefix",destination.prefix)}
    }
    update.Stdout=cmd.OutOrStdout();update.Stderr=cmd.ErrOrStderr()
    if err:=d.run(update);err!=nil{
        failure:=commandError(installCtx,err)
        // brew may fail after linking the new keg. Probe its own prefix with
        // a fresh deadline, but never assume success or replay an installation.
        if destination.brew!=""&&!errors.Is(failure,context.Canceled)&&cmd.Context().Err()==nil{
            if verifyCore(cmd.Context(),d,destination,next,verify)==nil{
                return fmt.Errorf("Homebrew did not finish, but Janus Core v%s was verified at %s: %w",next,*verify,failure)
            }
        }
        return fmt.Errorf("upgrade failed: %w; inspect the installation before retrying",failure)
    }
    return verifyCore(cmd.Context(),d,destination,next,verify)
}
func verifyCore(parent context.Context,d dependencies,destination target,next string,verify *string)error{
    ctx,cancel:=context.WithTimeout(parent,15*time.Second);defer cancel()
    if destination.brew!=""{
        prefix,err:=d.output(brewCommand(ctx,destination.brew,"--prefix"))
        if err!=nil{return fmt.Errorf("post-upgrade Formula lookup failed: %w",commandError(ctx,err))}
        dir:=strings.TrimSpace(string(prefix))
        if !filepath.IsAbs(dir){return errors.New("post-upgrade Formula lookup returned an invalid prefix")}
        *verify=filepath.Join(dir,"opt","janus","bin","janus")
    }
    output,err:=d.output(exec.CommandContext(ctx,*verify,"version"));if err!=nil{return fmt.Errorf("post-upgrade verification failed: %w",commandError(ctx,err))}
    if err:=verifyVersionOutput(string(output),next);err!=nil{return err}
    return nil
}
func verifyVersionOutput(output,next string)error{
    lines:=strings.Split(output,"\n")
    if len(lines)!=3||lines[2]!=""||lines[1]!=metadata.Repository{return errors.New("installed executable metadata does not match this repository")}
    for _,name:=range []string{metadata.DisplayName,"janus"}{
        prefix:=name+" version "+next+" ("
        if strings.HasPrefix(lines[0],prefix)&&strings.HasSuffix(lines[0],")"){
            if _,err:=time.Parse("2006-01-02",strings.TrimSuffix(strings.TrimPrefix(lines[0],prefix),")"));err==nil{return nil}
        }
    }
    return errors.New("installed executable version does not match confirmed target")
}
func adoptionPath(executable string)error{
    prefix:=filepath.Dir(filepath.Dir(executable))
    if runtime.GOOS!="darwin"||(runtime.GOARCH!="arm64"&&runtime.GOARCH!="amd64"){return errors.New("no precompiled Janus release for this platform")}
    if filepath.Base(executable)!="janus"||filepath.Base(filepath.Dir(executable))!="bin"||prefix=="/"||prefix=="/usr"||prefix=="/opt/local"||strings.HasPrefix(prefix,"/nix/"){return errors.New("unsupported installation layout; install explicitly with install.sh --prefix PREFIX or use the owning package manager")}
    for dir:=prefix;dir!="/"&&dir!=".";dir=filepath.Dir(dir){
        if _,err:=os.Stat(filepath.Join(dir,"go.mod"));err==nil{return errors.New("source build; rebuild with make build or install explicitly with ./install.sh --local build --prefix PREFIX")}
    }
    return nil
}
