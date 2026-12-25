package cli

import (
    "os"
    "slices"
    "strings"
    "testing"
    "unicode"
    "unicode/utf8"

    "github.com/rivo/uniseg"
)

func historyTestRows(t *testing.T,role,text string,width int,color bool)[]string{
    t.Helper()
    h:=&viewportHistory{}
    if !h.addMessage(role,text,width,color){t.Fatal("unexpected history limit")}
    rows:=slices.Clone(h.older);slices.Reverse(rows)
    for _,row:=range rows{
        if !utf8.ValidString(row)||viewportText(row,width)!=row{t.Fatalf("unsafe or overflowing row: %q",row)}
        if !color&&strings.Contains(row,"\x1b"){t.Fatalf("unexpected color: %q",row)}
    }
    return rows
}

func TestHistoryRenderPrompt(t *testing.T){
    t.Setenv("NO_COLOR","")
    rows:=historyTestRows(t,"user","**literal**\n`ls`",24,true)
    if !slices.Equal(rows,[]string{"› **literal**","  `ls`"}){t.Fatal(rows)}
    if err:=os.Unsetenv("NO_COLOR");err!=nil{t.Fatal(err)}
    rows=historyTestRows(t,"user","你好👩🏽‍💻x",6,true)
    if len(rows)!=2{t.Fatal(rows)}
    for _,row:=range rows{
        if !strings.HasPrefix(row,"\x1b[48;2;35;53;70;38;5;255m")||!strings.HasSuffix(row,historyReset){t.Fatal(row)}
        plain:=strings.TrimSuffix(strings.TrimPrefix(row,historyPrompt),historyReset)
        if uniseg.StringWidth(plain)!=6{t.Fatalf("user background not padded: %q",row)}
    }
    if !strings.Contains(rows[0],"› 你好")||!strings.Contains(rows[1],"👩🏽‍💻x"){t.Fatal(rows)}
}

func TestHistoryRenderMarkdown(t *testing.T){
    t.Setenv("NO_COLOR","")
    if err:=os.Unsetenv("NO_COLOR");err!=nil{t.Fatal(err)}
    text:="## Heading\n- **bold** and `code`\n  + nested\n1. one\n> quoted\n\n```go\n  # **literal**\n```\n~~~\n- __literal__\n~~~\nDone"
    want:=[]string{"Heading","• bold and code","  • nested","1. one","│ quoted","","│   # **literal**","│ - __literal__","Done"}
    for _,role:=range []string{"assistant","agent"}{
        if rows:=historyTestRows(t,role,text,40,false);!slices.Equal(rows,want){t.Fatalf("%q",rows)}
        rows:=historyTestRows(t,role,text,40,true)
        if len(rows)!=len(want)||rows[0]!="\x1b[1;38;5;221mHeading"+historyReset||
            !strings.Contains(rows[1],historyStrong+"bold"+historyReset)||!strings.Contains(rows[1],"\x1b[38;5;183mcode"+historyReset){t.Fatal(rows)}
        for _,i:=range []int{6,7}{
            if rows[i]!="\x1b[38;5;114m"+want[i]+historyReset{t.Fatalf("fenced code %q",rows[i])}
        }
        for _,row:=range rows{
            if strings.Contains(row,"\x1b")&&!strings.HasSuffix(row,historyReset){t.Fatalf("style leaked: %q",row)}
        }
    }
    if rows:=historyTestRows(t,"assistant","- 123456789",6,false);!slices.Equal(rows,[]string{"• 1234","  5678","  9"}){t.Fatal(rows)}
}

func TestHistoryRenderSafety(t *testing.T){
    attack:="safe\x1b[2J\x1b[?1049l\x1b]52;c;payload\a\x1bPpayload\x1b\\\u009b31m\u009dpayload\u009c\x1b[31m\u202e\r\x00\x7fend"
    for _,role:=range []string{"user","agent","system","tool","\x1b]52;c;payload\a"}{
        got:=strings.Join(historyTestRows(t,role,attack,40,false),"")
        if !strings.HasSuffix(got,"safeend")||strings.Contains(got,"payload")||strings.IndexFunc(got,unicode.IsControl)!=-1{t.Fatalf("unsafe text %q",got)}
    }
    if rows:=historyTestRows(t,"assistant","中文👨‍👩‍👧‍👦e\u0301",4,false);!slices.Equal(rows,[]string{"中文","👨‍👩‍👧‍👦e\u0301"}){t.Fatal(rows)}
    for _,w:=range []int{1,2,3,4,8}{
        historyTestRows(t,"user","中🙂e\u0301\n\xff",w,true)
        historyTestRows(t,"assistant","## **你好** `🇨🇳`",w,true)
    }
}

func TestHistoryRenderBounds(t *testing.T){
    h:=&viewportHistory{bytes:viewportHistoryBytes-4}
    if h.addMessage("assistant","first\nlast",40,false)||!slices.Equal(h.older,[]string{"last"})||!h.done{t.Fatal("byte limit or reversed order")}
    h=&viewportHistory{}
    if h.addMessage("assistant",strings.Repeat("a\n",viewportHistoryLines+1)+"newest",40,false)||len(h.older)!=viewportHistoryLines||h.older[0]!="newest"{t.Fatal("row budget lost newest lines")}
    rows:=historyTestRows(t,"assistant",strings.Repeat("中",1<<20)+"END",80,false)
    if len(rows)>4000||rows[0]!="…"||!strings.HasSuffix(rows[len(rows)-1],"END"){t.Fatal("long message not bounded")}
    rows=historyTestRows(t,"user","a"+strings.Repeat("\u0301",30000)+"end",20,false)
    if len(rows)!=1||len(rows[0])>32||!strings.HasSuffix(rows[0],"end"){t.Fatal("oversized combining sequence")}
}
