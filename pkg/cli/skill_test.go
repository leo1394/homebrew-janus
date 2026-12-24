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
    if out:=run();!strings.Contains(out,"No supported agent")||!strings.Contains(out,"janus skill install --output"){t.Fatal("empty PATH",out)}
    for _,name:=range strings.Fields("codex claude codebuddy opencode kimi pi cursor-agent agy dsh zcode grok"){
        if err:=os.WriteFile(filepath.Join(bin,name),[]byte("#!/bin/sh\nexit 1\n"),0700);err!=nil{t.Fatal(err)}
    }
    if count:=strings.Count(run(),"Registered:");count!=10{t.Fatalf("registered %d distinct paths",count)}
    for _,root:=range strings.Fields(".agents .claude .codebuddy .config/opencode .pi/agent .cursor .gemini/config .dsh .zcode .grok"){
        data,err:=os.ReadFile(filepath.Join(home,root,"skills","janus-confidential","SKILL.md"));if err!=nil||!bytes.Equal(data,skillEntry){t.Fatal(root,err)}
    }
    custom:=filepath.Join(home,".claude","skills","janus-confidential","SKILL.md")
    if err:=os.WriteFile(custom,[]byte("personal skill"),0600);err!=nil{t.Fatal(err)}
    out:=run();if strings.Count(out,"Already registered:")!=9||!strings.Contains(out,"Skipped existing skill"){t.Fatal(out)}
    if data,err:=os.ReadFile(custom);err!=nil||string(data)!="personal skill"{t.Fatal("overwrote custom skill")}
}

func TestSkillInstallOutputSkipsDiscovery(t *testing.T){
    home:=t.TempDir();bin:=t.TempDir();t.Chdir(home);t.Setenv("HOME",home);t.Setenv("PATH",bin)
    run:=func(dir string)(string,error){
        var out bytes.Buffer;cmd:=skillCommand();cmd.SilenceErrors=true;cmd.SilenceUsage=true
        cmd.SetArgs([]string{"install","--output",dir});cmd.SetOut(&out);err:=cmd.Execute();return out.String(),err
    }
    if _,err:=run("");err==nil{t.Fatal("empty directory accepted")}
    if _,err:=os.Lstat("janus-confidential");!os.IsNotExist(err){t.Fatal("wrote to working directory")}
    root:="import skills"
    path:=filepath.Join(root,"janus-confidential","SKILL.md")
    if out,err:=run(root);err!=nil||!strings.HasPrefix(out,"Exported:")||!strings.Contains(out,path){t.Fatal(out,err)}
    if data,err:=os.ReadFile(path);err!=nil||!bytes.Equal(data,skillEntry){t.Fatal("unexpected skill entry",err)}
    if err:=os.WriteFile(filepath.Join(bin,"codex"),[]byte("#!/bin/sh\nexit 1\n"),0700);err!=nil{t.Fatal(err)}
    if out,err:=run(filepath.Join(home,root));err!=nil||!strings.HasPrefix(out,"Already exported:"){t.Fatal(out,err)}
    if _,err:=os.Lstat(".agents");!os.IsNotExist(err){t.Fatal("also registered a detected agent")}
    if err:=os.WriteFile(path,[]byte("custom"),0600);err!=nil{t.Fatal(err)}
    if out,err:=run(root);err!=nil||!strings.HasPrefix(out,"Skipped existing skill:"){t.Fatal(out,err)}
    if data,err:=os.ReadFile(path);err!=nil||string(data)!="custom"{t.Fatal("replaced custom skill")}
    if _,err:=run(path);err==nil{t.Fatal("accepted a file as a directory")}
}
