package cli

import (
    "bytes"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestSkillInstallDetectedAgents(t *testing.T){
    home:=t.TempDir();bin:=t.TempDir();t.Setenv("HOME",home);t.Setenv("PATH",bin)
    for _,key:=range []string{"DSH_HOME","PI_CODING_AGENT_DIR","OPENCODE_CONFIG_DIR","XDG_CONFIG_HOME","CLAUDE_CONFIG_DIR"}{t.Setenv(key,"")}
    run:=func()string{t.Helper();var out bytes.Buffer;cmd:=skillCommand();cmd.SetArgs([]string{"install"});cmd.SetOut(&out);if err:=cmd.Execute();err!=nil{t.Fatal(err)};return out.String()}
    if !strings.Contains(run(),"No supported agent"){t.Fatal("empty PATH")}
    for _,name:=range strings.Fields("codex claude codebuddy opencode kimi pi cursor-agent agy dsh zcode"){
        if err:=os.WriteFile(filepath.Join(bin,name),[]byte("#!/bin/sh\nexit 1\n"),0700);err!=nil{t.Fatal(err)}
    }
    if count:=strings.Count(run(),"Registered:");count!=9{t.Fatalf("registered %d distinct paths",count)}
    for _,root:=range strings.Fields(".agents .claude .codebuddy .config/opencode .pi/agent .cursor .gemini/antigravity-cli .dsh .zcode"){
        data,err:=os.ReadFile(filepath.Join(home,root,"skills","janus-confidential","SKILL.md"));if err!=nil||!bytes.Equal(data,skillEntry){t.Fatal(root,err)}
    }
    custom:=filepath.Join(home,".claude","skills","janus-confidential","SKILL.md")
    if err:=os.WriteFile(custom,[]byte("personal skill"),0600);err!=nil{t.Fatal(err)}
    out:=run();if strings.Count(out,"Already registered:")!=8||!strings.Contains(out,"Skipped existing skill"){t.Fatal(out)}
    if data,err:=os.ReadFile(custom);err!=nil||string(data)!="personal skill"{t.Fatal("overwrote custom skill")}
}
