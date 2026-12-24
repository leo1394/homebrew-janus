// Package credentialinput selects where a human can enter a new credential.
// It does not choose an authentication policy or carry secret data.
package credentialinput

import (
    "context"
    "errors"
    "os"
    "runtime"
    "syscall"

    "golang.org/x/sys/unix"
    "golang.org/x/term"
)

const (
    GUI="gui"
    TTY="tty"
    Unavailable="unavailable"
)

type inputKey struct{}

func WithMode(ctx context.Context,mode string)context.Context{
    return context.WithValue(ctx,inputKey{},mode)
}

func Mode(ctx context.Context)string{
    if mode,ok:=ctx.Value(inputKey{}).(string);ok{return mode}
    return Resolve("auto")
}

func foreground()bool{
    if !term.IsTerminal(0)||!term.IsTerminal(2){return false}
    in,e:=os.Stdin.Stat();out,f:=os.Stderr.Stat()
    if e!=nil||f!=nil||!os.SameFile(in,out){return false}
    group,err:=unix.IoctlGetInt(0,unix.TIOCGPGRP)
    return err==nil&&group==syscall.Getpgrp()
}

func desktop()bool{
    if runtime.GOOS=="darwin"{
        info,err:=os.Stat("/dev/console")
        return err==nil&&int(info.Sys().(*syscall.Stat_t).Uid)==os.Getuid()
    }
    _,err:=os.Stat("/usr/bin/zenity")
    return err==nil&&os.Getenv("WAYLAND_DISPLAY")!=""
}

func Resolve(request string)string{
    return resolve(request,desktop(),foreground(),os.Getenv)
}

func resolve(request string,gui,tty bool,getenv func(string)string)string{
    remote:=getenv("SSH_TTY")!=""||getenv("SSH_CONNECTION")!=""||getenv("SSH_CLIENT")!=""
    if request==GUI{return GUI}
    if request=="auto"&&gui&&!remote&&getenv("CI")==""&&getenv("JANUS_NONINTERACTIVE")==""{return GUI}
    for _,key:=range []string{"CI","JANUS_NONINTERACTIVE","GITHUB_ACTIONS","GITLAB_CI","JENKINS_URL","CODEX_THREAD_ID","CODEX_CI","CODEX_SANDBOX","CLAUDECODE","CURSOR_AGENT","JANUS_AGENT","OPENCODE","PI_CODING_AGENT_DIR","KIMI_CODE","CODEBUDDY","AGENT"}{
        if getenv(key)!=""{return Unavailable}
    }
    if tty&&(request==TTY||request=="auto"){return TTY}
    return Unavailable
}

var ErrUnavailable=errors.New("credential entry requires a private interactive terminal (SSH with a PTY) or --input gui on a desktop; pipes, CI and agent terminals cannot enter passwords")
