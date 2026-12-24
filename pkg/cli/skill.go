package cli

import (
    "bytes"
    _ "embed"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "strings"

    "github.com/spf13/cobra"
)

//go:embed skills/janus-confidential/SKILL.md
var skillEntry []byte

//go:embed skills/guide.md
var skillGuide string

var skillAgents=[]struct{command,root,override string}{
    {"codex",".agents",""},{"claude",".claude","CLAUDE_CONFIG_DIR"},{"codebuddy",".codebuddy",""},
    {"opencode",".config/opencode","OPENCODE_CONFIG_DIR"},{"kimi",".agents",""},{"pi",".pi/agent","PI_CODING_AGENT_DIR"},
    {"cursor-agent",".cursor",""},{"agy",".gemini/config",""},{"dsh",".dsh","DSH_HOME"},{"zcode",".zcode",""},
    {"grok",".grok",""},
}

func skillCommand()*cobra.Command{
    cmd:=&cobra.Command{Use:"skill",Short:"Register the Janus skill with installed agents."}
    cmd.AddCommand(&cobra.Command{Use:"guide",Short:"Print the agent workflow for this version.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        _,err:=io.WriteString(cmd.OutOrStdout(),skillGuide);return err
    }})
    var output string
    install:=&cobra.Command{Use:"install",Short:"Install the skill for agents on PATH or export it for local installation.",Example:"  janus skill install\n  janus skill install --output ./skills",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        if cmd.Flags().Changed("output"){
            if strings.TrimSpace(output)==""{return errors.New("--output requires a directory")}
            root,err:=filepath.Abs(output);if err!=nil{return err}
            dir:=filepath.Join(root,"janus-confidential")
            status,err:=writeSkill(dir,"Exported","Already exported");if err!=nil{return err}
            _,err=fmt.Fprintf(cmd.OutOrStdout(),"%s: %s\n",status,filepath.Join(dir,"SKILL.md"))
            return err
        }
        home,err:=os.UserHomeDir();if err!=nil{return err}
        seen:=map[string]bool{};var failures []error
        for _,agent:=range skillAgents{
            if _,err:=exec.LookPath(agent.command);err!=nil{continue}
            root:=filepath.Join(home,agent.root)
            if agent.command=="opencode"&&os.Getenv("XDG_CONFIG_HOME")!=""{root=filepath.Join(os.Getenv("XDG_CONFIG_HOME"),"opencode")}
            if value:=os.Getenv(agent.override);value!=""{root=value}
            dir:=filepath.Join(root,"skills","janus-confidential")
            if !filepath.IsAbs(dir){failures=append(failures,fmt.Errorf("%s: skill directory must be absolute",agent.command));continue}
            if seen[dir]{continue};seen[dir]=true
            status,err:=writeSkill(dir,"Registered","Already registered");if err!=nil{failures=append(failures,fmt.Errorf("%s: %w",agent.command,err));continue}
            fmt.Fprintf(cmd.OutOrStdout(),"%s: %s\n",status,dir)
        }
        if len(seen)==0&&len(failures)==0{fmt.Fprintln(cmd.OutOrStdout(),"No supported agent found on PATH. Run janus skill install --output ./skills to export ./skills/janus-confidential/SKILL.md for local installation.")}
        return errors.Join(failures...)
    }}
    install.Flags().StringVar(&output,"output","","Export DIR/janus-confidential/SKILL.md without scanning PATH or registering agents")
    _=install.MarkFlagDirname("output")
    cmd.AddCommand(install)
    return cmd
}

func writeSkill(dir,created,unchanged string)(string,error){
    if err:=os.MkdirAll(filepath.Dir(dir),0700);err!=nil{return "",err}
    path:=filepath.Join(dir,"SKILL.md")
    if err:=os.Mkdir(dir,0700);err!=nil{
        if !errors.Is(err,os.ErrExist){return "",err}
        // Leave user directories and links untouched, including edited Janus skills.
        if info,e:=os.Lstat(dir);e==nil&&info.IsDir(){
            if info,e=os.Lstat(path);e==nil&&info.Mode().IsRegular()&&info.Size()==int64(len(skillEntry)){
                if data,e:=os.ReadFile(path);e==nil&&bytes.Equal(data,skillEntry){return unchanged,nil}
            }
        }
        return "Skipped existing skill",nil
    }
    f,err:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if err!=nil{os.Remove(dir);return "",err}
    _,err=f.Write(skillEntry);err=errors.Join(err,f.Close())
    if err!=nil{os.Remove(path);os.Remove(dir);return "",err}
    return created,nil
}
