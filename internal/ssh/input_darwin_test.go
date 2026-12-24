package ssh

import (
    "context"
    "net"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
)

// Bind a disposable socket to simulate the control master's readiness.
// No OpenSSH process or Keychain is used.
func TestInputMasterFixture(t *testing.T){
    if os.Getenv("JANUS_TEST_MASTER_FIXTURE")!="1"{return}
    address:=net.UnixAddr{Name:os.Getenv("JANUS_TEST_MASTER_PATH"),Net:"unix"}
    listener,err:=net.ListenUnix("unix",&address);if err!=nil{t.Fatal(err)}
    listener.SetUnlinkOnClose(false)
    listener.Close()
}

func TestTerminalCredentialCommitRequiresReadyMaster(t *testing.T){
    for _,scenario:=range []string{"denied","missing","ready","commit_failed"}{
        t.Run(scenario,func(t *testing.T){
            r,p:=fixture(t)
            r.Binary=filepath.Join(r.Store.Root,"fake-master")
            r.Helper=filepath.Join(r.Store.Root,"fake-helper")
            program,err:=os.Executable();if err!=nil{t.Fatal(err)}
            t.Setenv("JANUS_TEST_BINARY",program)
            t.Setenv("JANUS_TEST_MASTER_PATH",r.path(p))
            t.Setenv("JANUS_TEST_SCENARIO",scenario)
            t.Setenv("JANUS_SSH_TRIAL","untrusted")
            t.Setenv("JANUS_SSH_INPUT","gui")
            master:=`#!/bin/sh
case " $* " in *" -O "*) exit 0;; esac
test "$JANUS_SSH_INPUT" = tty && test "$SSH_ASKPASS_REQUIRE" = force || exit 1
test "$JANUS_SSH_DEVICE_ID" != "" && test "${#JANUS_SSH_TRIAL}" = 64 || exit 1
printf %s "$JANUS_SSH_TRIAL" > "$SSH_ASKPASS.token"
case "$JANUS_TEST_SCENARIO" in
    denied) exit 1;;
    missing) exit 0;;
    commit_failed) touch "$SSH_ASKPASS.fail";;
esac
export JANUS_TEST_MASTER_FIXTURE=1
exec "$JANUS_TEST_BINARY" -test.run '^TestInputMasterFixture$'
`
            helper:=`#!/bin/sh
test "$JANUS_SSH_TRIAL" = "$(cat "$0.token")" || exit 1
echo "$1" >> "$0.actions"
test ! -f "$0.fail"
`
            if err=os.WriteFile(r.Binary,[]byte(master),0700);err!=nil{t.Fatal(err)}
            if err=os.WriteFile(r.Helper,[]byte(helper),0700);err!=nil{t.Fatal(err)}
            err=r.Ensure(credentialinput.WithMode(context.Background(),credentialinput.TTY),p)
            if (err==nil)!=(scenario=="ready"){t.Fatal("unexpected master result",err)}
            actions,e:=os.ReadFile(r.Helper+".actions");if e!=nil{t.Fatal(e)}
            want:="--discard-ssh"
            if scenario=="ready"{want="--commit-ssh"}
            if scenario=="commit_failed"{want="--commit-ssh\n--discard-ssh"}
            if strings.TrimSpace(string(actions))!=want{t.Fatal("unexpected candidate lifecycle")}
        })
    }
}
