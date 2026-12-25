package cli

import (
    "os"
    "regexp"
    "strings"
    "unicode"
    "unicode/utf8"

    "github.com/rivo/uniseg"
)

// Native messages are untrusted prose, not VT rows. Strip terminal strings
// (including clipboard and hyperlink payloads) before adding our own SGR.
func cleanHistoryMessage(text string)string{
    var out strings.Builder
    const (plain=iota;escape;csi;payload)
    state:=plain
    escaped:=false
    for _,r:=range text{
        if r=='\n'||r=='\u2028'||r=='\u2029'{
            out.WriteByte('\n');state=plain;escaped=false;continue
        }
        if state==payload{
            if r==7||r==0x9c||escaped&&r=='\\'{state=plain}
            escaped=r==27;continue
        }
        switch r{
        case 27:state=escape;continue
        case 0x9b:state=csi;continue
        case 0x90,0x98,0x9d,0x9e,0x9f:state=payload;escaped=false;continue
        }
        if state==escape{
            switch r{
            case '[':state=csi
            case ']', 'P', 'X', '^', '_':state=payload;escaped=false
            default:state=plain
            }
            continue
        }
        if state==csi{
            if r>=0x40&&r<=0x7e{state=plain}
            continue
        }
        if r=='\t'{out.WriteString("    ");continue}
        if !unicode.IsControl(r)&&!unicode.Is(unicode.Bidi_Control,r){out.WriteRune(r)}
    }
    return out.String()
}

const (
    historyPrompt="\x1b[48;2;35;53;70;38;5;255m"
    historyHeading="\x1b[1;38;5;221m"
    historyStrong="\x1b[1m"
    historyCode="\x1b[38;5;183m"
    historyCodeBlock="\x1b[38;5;114m"
    historyMuted="\x1b[2m"
    historyReset="\x1b[0m"
)

var historyBlock=regexp.MustCompile("^( {0,3})(#{1,6}|[-+*]|[0-9]{1,9}[.)]|>) +")
var historyInline=regexp.MustCompile("`([^`]+)`|\\*\\*([^*]+)\\*\\*|__([^_]+)__")

type historyRenderer struct{
    width,cells int
    color,user bool
    row strings.Builder
    style,indent string
    rows []string
    total int
}

func(r *historyRenderer)write(text,style string){
    if r.color&&style!=r.style{
        if r.style!=""{r.row.WriteString(historyReset)}
        r.row.WriteString(style);r.style=style
    }
    r.row.WriteString(text)
}

func(r *historyRenderer)finish(){
    if r.user&&r.color{r.write(strings.Repeat(" ",r.width-r.cells),historyPrompt)}
    r.write("","")
    // Keep newest rows plus one overflow row so h.add owns the limit signal.
    if len(r.rows)<=viewportHistoryLines{r.rows=append(r.rows,r.row.String())}else{r.rows[r.total%len(r.rows)]=r.row.String()}
    r.total++
    r.row.Reset();r.cells=0
}

func(r *historyRenderer)span(text,style string){
    g:=uniseg.NewGraphemes(text)
    for g.Next(){
        cluster,cells:=g.Str(),g.Width()
        if cells>r.width||len(cluster)>256{cluster="�";cells=1}
        if r.cells+cells>r.width{
            r.finish()
            if len(r.indent)+cells<=r.width{
                r.write(r.indent,style);r.cells=len(r.indent)
            }
        }
        r.write(cluster,style);r.cells+=cells
    }
}

func(r *historyRenderer)line(prefix,text,style string,markdown bool){
    r.indent=""
    if n:=uniseg.StringWidth(prefix);n>0&&n+2<=r.width{
        r.write(prefix,style);r.cells=n;r.indent=strings.Repeat(" ",n)
    }
    for markdown{
        match:=historyInline.FindStringIndex(text)
        if match==nil{break}
        r.span(text[:match[0]],style)
        token:=text[match[0]:match[1]]
        if token[0]=='`'{r.span(token[1:len(token)-1],historyCode)}else{r.span(token[2:len(token)-2],historyStrong)}
        text=text[match[1]:]
    }
    r.span(text,style);r.finish()
}

// Parse only native assistant messages. Fenced text and user prompts stay
// literal, including inline markup, indentation and blank lines.
func(h *viewportHistory)addMessage(role,text string,width int,color bool)bool{
    if _,off:=os.LookupEnv("NO_COLOR");off{color=false}
    if len(role)>64{role=""}
    role=strings.ToLower(strings.TrimSpace(role))
    r:=historyRenderer{width:max(1,min(width,400)),color:color,user:role=="user"}
    // Bound work before sanitizing or parsing even a single hostile long line.
    const maxMessageBytes=256<<10
    if len(text)>maxMessageBytes{
        text=text[len(text)-maxMessageBytes:]
        for len(text)>0&&!utf8.RuneStart(text[0]){text=text[1:]}
        text="…\n"+text
    }
    text=strings.TrimSuffix(cleanHistoryMessage(text),"\n")
    first:=true
    fence:=""
    for line:=range strings.SplitSeq(text,"\n"){
        prefix,style:="",""
        markdown:=role=="assistant"||role=="agent"
        switch{
        case r.user:
            style=historyPrompt;prefix="  ";if first{prefix="› "}
        case !markdown:
            style=historyMuted
            if first{
                switch role{case "system":prefix="System · ";case "tool":prefix="Tool · ";default:prefix="· "}
            }
        default:
            trimmed:=strings.TrimLeft(line," ")
            if fence!=""{
                if strings.HasPrefix(trimmed,fence)&&strings.Trim(trimmed,fence[:1]+" ")==""{fence="";continue}
                prefix="│ ";style=historyCodeBlock;markdown=false
            }else if strings.HasPrefix(trimmed,"```")||strings.HasPrefix(trimmed,"~~~"){
                fence=trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed,trimmed[:1]))]
                continue
            }else if m:=historyBlock.FindStringSubmatch(line);m!=nil{
                line=line[len(m[0]):]
                switch m[2][0]{
                case '#':style=historyHeading
                case '>':prefix="│ ";style=historyMuted
                case '-', '+', '*':prefix=m[1]+"• "
                default:prefix=m[1]+m[2]+" "
                }
            }
        }
        r.line(prefix,line,style,markdown);first=false
    }
    for i:=r.total-1;i>=r.total-len(r.rows);i--{
        if !h.add(r.rows[i%len(r.rows)]){return false}
    }
    return true
}
