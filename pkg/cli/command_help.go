package cli

import (
    "fmt"
    "io"
    "regexp"
    "sort"
    "strconv"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/spf13/cobra"
)

func init(){cobra.AddTemplateFunc("janusCommandGroups",groupedCommands)}

func configureCommandHelp(root *cobra.Command){
    original:=`Available Commands:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}`
    replacement:=`{{if .HasParent}}`+original+`{{else}}Available Commands:
{{janusCommandGroups .}}{{end}}`
    usage:=strings.Replace(root.UsageTemplate(),original,replacement,1)
    usage=strings.Replace(usage,`{{.CommandPath}} [command]`,`{{.CommandPath}} [command]{{if not .HasParent}} [subcommand] [flags]{{end}}`,1)
    root.SetUsageTemplate(usage)
    var visit func(*cobra.Command)
    visit=func(cmd *cobra.Command){
        if cmd!=root && cmd.HasSubCommands() && !cmd.Runnable(){
            cmd.Args=func(cmd *cobra.Command,args []string)error{
                if len(args)==0{return nil}
                return unknownSubcommand(cmd,args[0])
            }
            cmd.RunE=func(cmd *cobra.Command,args []string)error{return cmd.Help()}
        }
        for _,child:=range cmd.Commands(){visit(child)}
    }
    visit(root)
}

func unknownSubcommand(cmd *cobra.Command,word string)error{
    message:=fmt.Sprintf("unknown command %q for %q",word,cmd.CommandPath())
    if !cmd.DisableSuggestions{
        if cmd.SuggestionsMinimumDistance<=0{cmd.SuggestionsMinimumDistance=2}
        if suggestions:=cmd.SuggestionsFor(word);len(suggestions)>0{message+="\n\nDid you mean this?\n\t"+strings.Join(suggestions,"\n\t")}
    }
    return fmt.Errorf("%s",message)
}

func groupedCommands(root *cobra.Command)string{
    groups:=[][]string{{"connect","devices","disconnect","plugin","profile","remove","rename","rotate","spawn"},{"agent","bridge","skill"},{"approval","browser","credential","session"},{"install","pair"},{"help","upgrade","version"}}
    commands:=map[string]*cobra.Command{};width:=0
    for _,cmd:=range root.Commands(){if cmd.IsAvailableCommand()||cmd.Name()=="help"{commands[cmd.Name()]=cmd;if len(cmd.Name())>width{width=len(cmd.Name())}}}
    var blocks []string
    for _,group:=range groups{
        var lines []string
        for _,name:=range group{if cmd:=commands[name];cmd!=nil{lines=append(lines,fmt.Sprintf("  %-*s %s",width,name,cmd.Short));delete(commands,name)}}
        if len(lines)>0{blocks=append(blocks,strings.Join(lines,"\n"))}
    }
    var extra []string
    for _,cmd:=range root.Commands(){if commands[cmd.Name()]!=nil{extra=append(extra,fmt.Sprintf("  %-*s %s",width,cmd.Name(),cmd.Short))}}
    if len(extra)>0{blocks=append(blocks,strings.Join(extra,"\n"))}
    return strings.Join(blocks,"\n\n")
}

var unknownCommandPattern=regexp.MustCompile(`^unknown command ("(?:[^"\\]|\\.)*") for ("(?:[^"\\]|\\.)*")(?:\n|$)`)
func renderUnknownCommand(out io.Writer,cmd *cobra.Command,err error)bool{
    if cmd==nil{return false}
    match:=unknownCommandPattern.FindStringSubmatch(err.Error());if match==nil{return false}
    word,e:=strconv.Unquote(match[1]);if e!=nil{return false};path,e:=strconv.Unquote(match[2]);if e!=nil{return false}
    parent:=cmd.Root()
    for _,part:=range strings.Fields(strings.TrimPrefix(path,parent.Name())){
        var next *cobra.Command;for _,child:=range parent.Commands(){if child.Name()==part{next=child;break}}
        if next==nil{return false};parent=next
    }
    if parent.CommandPath()!=path{return false}
    style:=terminal.New(out)
    word=strings.Join(strings.Fields(diagnosticText(word))," ")
    fmt.Fprintf(out,"%s: %s is not a %s command. See '%s --help'.\n",path,style.Failure(strconv.Quote(word)),path,path)
    suggestions:=parent.SuggestionsFor(word)
    if len(suggestions)==0&&!parent.DisableSuggestions&&len([]rune(word))<=128{
        best:=int(^uint(0)>>1)
        for _,child:=range parent.Commands(){
            if child.Hidden||(!child.IsAvailableCommand()&&child.Name()!="help"){continue}
            distance:=commandDistance(strings.ToLower(word),strings.ToLower(child.Name()))
            if distance<best{best=distance;suggestions=nil};if distance==best{suggestions=append(suggestions,child.Name())}
        }
    }
    sort.Strings(suggestions);if len(suggestions)>3{suggestions=suggestions[:3]}
    if len(suggestions)>0{
        fmt.Fprintln(out,"\nThe most similar commands are:")
        for _,name:=range suggestions{fmt.Fprintln(out,"  "+name)}
    }
    return true
}
func commandDistance(a,b string)int{
    left,right:=[]rune(a),[]rune(b);previous:=make([]int,len(right)+1)
    for j:=range previous{previous[j]=j}
    for i,x:=range left{
        current:=make([]int,len(right)+1);current[0]=i+1
        for j,y:=range right{
            cost:=1;if x==y{cost=0};value:=previous[j]+cost
            if previous[j+1]+1<value{value=previous[j+1]+1};if current[j]+1<value{value=current[j]+1};current[j+1]=value
        }
        previous=current
    }
    return previous[len(right)]
}
