//go:build darwin && !janus_no_plugins

package approvalplugin

import (
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
)

func TestReinstallKeepsOriginalLaunchAgentPath(t *testing.T){
    dir:=filepath.Join(t.TempDir(),"Library","Application Support","JanusApproval")
    if err:=os.MkdirAll(dir,0700);err!=nil{t.Fatal(err)}
    h:=transportHost{dir:dir,uid:uint32(os.Getuid())}
    current:=filepath.Join(dir,"libexec","janus-approval")
    old:=filepath.Join(dir,"janus-approval")
    if h.binary()!=current{t.Fatal("fresh installation")}
    for _,test:=range []struct{program,want string}{{old,old},{current,current},{"/tmp/untrusted",current}}{
        job,_:=json.Marshal(map[string][]string{"ProgramArguments":{test.program,"serve"}})
        if err:=os.WriteFile(filepath.Join(dir,"disabled-agent.plist"),job,0600);err!=nil{t.Fatal(err)}
        if got:=h.binary();got!=test.want{t.Fatal("retired agent",got)}
        if err:=os.MkdirAll(filepath.Dir(h.plist()),0700);err!=nil{t.Fatal(err)}
        if err:=os.Rename(filepath.Join(dir,"disabled-agent.plist"),h.plist());err!=nil{t.Fatal(err)}
        if got:=h.binary();got!=test.want{t.Fatal("restored agent",got)}
        if err:=os.Remove(h.plist());err!=nil{t.Fatal(err)}
    }
}
