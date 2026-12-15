package cli

import (
    "bufio"
    "errors"
    "io"
    "strings"

    "github.com/rivo/uniseg"
    "github.com/leo1394/homebrew-janus/internal/mobilesqlite/engine"
)

// Format only the display of .schema. The original SQL is never executed or
// rewritten in the database and remains available verbatim in JSON mode.
func sqliteSchema(out io.Writer,r engine.Result,width int,vertical bool)error{
    w:=bufio.NewWriter(out)
    for i,row:=range r.Rows{
        if len(row)!=1||row[0].Type!="text"{return errors.New("invalid SQLite schema result")}
        if vertical{sqliteRowTitle(w,i+1,width)}else if i>0{w.WriteByte('\n')}
        for _,line:=range sqliteDDL(row[0].Value,width){
            sqliteSchemaLine(w,line,width)
        }
    }
    return sqliteSummary(w,r)
}

func sqliteSchemaLine(w *bufio.Writer,line string,width int){
    indent:=""
    used:=0
    for len(line)>0{
        rest:=strings.TrimLeft(line," ")
        if rest==""{break}
        gap:=len(line)-len(rest)
        token:=sqliteDDLToken(rest)
        size:=uniseg.StringWidth(token)
        if used>0&&gap>0&&used+gap+size>width{
            w.WriteByte('\n')
            indent="    ";used=0;gap=0
        }
        if used==0{w.WriteString(indent);used=len(indent)}
        w.WriteString(strings.Repeat(" ",gap))
        used+=gap
        if used+size<=width{
            w.WriteString(token);used+=size
        }else{
            g:=uniseg.NewGraphemes(token)
            for g.Next(){
                if used+g.Width()>width{w.WriteString("\n    ");used=4}
                w.WriteString(g.Str());used+=g.Width()
            }
        }
        line=rest[len(token):]
    }
    w.WriteByte('\n')
}

const ddlSpace=" \t\r\n\f"

// Treat quoted identifiers, strings and comments as indivisible tokens. In
// particular, commas and parentheses inside them are not column separators.
func sqliteDDLToken(s string)string{
    switch s[0]{
    case '\'', '"', '`', '[':
        end:=s[0];if end=='['{end=']'}
        for i:=1;i<len(s);i++{
            if s[i]!=end{continue}
            if end!=']'&&i+1<len(s)&&s[i+1]==end{i++;continue}
            return s[:i+1]
        }
        return s
    case '(',')',',',';':return s[:1]
    }
    if strings.HasPrefix(s,"--"){
        if i:=strings.IndexByte(s,'\n');i>=0{return s[:i]}
        return s
    }
    if strings.HasPrefix(s,"/*"){
        if i:=strings.Index(s[2:],"*/");i>=0{return s[:i+4]}
        return s
    }
    for i:=1;i<len(s);i++{
        if strings.IndexByte(ddlSpace+"(),;'\"`[",s[i])>=0||strings.HasPrefix(s[i:],"--")||strings.HasPrefix(s[i:],"/*"){return s[:i]}
    }
    return s
}

func sqliteDDL(sql string,width int)[]string{
    var lines []string
    var line strings.Builder
    depth:=0
    kind,indent:="",""
    flush:=func(){
        if line.Len()>0{lines=append(lines,indent+line.String());line.Reset()}
    }
    for len(sql)>0{
        rest:=strings.TrimLeft(sql,ddlSpace)
        if rest==""{break}
        space:=len(rest)!=len(sql)
        token:=sqliteDDLToken(rest)
        sql=rest[len(token):]
        word:=strings.ToUpper(token)
        if kind==""{
            switch word{case "TABLE","INDEX","VIEW","TRIGGER":kind=word}
        }
        if strings.HasPrefix(token,"--"){
            if line.Len()>0{line.WriteByte(' ')}
            line.WriteString(sqliteText(strings.TrimSuffix(token,"\r")))
            flush();continue
        }
        if token=="("{
            depth++
            if depth==1&&kind=="TABLE"{space=true}
        }else if token==")"{
            if depth==1&&kind=="TABLE"{flush();indent=""}
            depth--
        }
        if depth==0{
            switch kind{
            case "TRIGGER":
                if word=="BEGIN"||word=="END"&&line.Len()==0{flush();indent=""}
            case "VIEW":
                switch word{case "SELECT","FROM","WHERE","GROUP","ORDER","HAVING","LIMIT","UNION":flush();indent="  "}
            }
        }
        if line.Len()>0&&space&&token!=","&&token!=")"&&token!=";"{line.WriteByte(' ')}
        line.WriteString(sqliteText(token))
        switch{
        case kind=="TABLE"&&depth==1&&(token=="("||token==","):
            flush();indent="  "
        case kind=="TRIGGER"&&depth==0&&word=="BEGIN":
            flush();indent="  "
        case token==";"&&depth==0:
            flush()
        case token==",":
            sql=strings.TrimLeft(sql,ddlSpace)
            if sql!=""&&!strings.HasPrefix(sql,")"){line.WriteByte(' ')}
        }
    }
    if line.Len()>0{line.WriteByte(';');flush()}
    if kind=="TABLE"{sqliteAlignColumns(lines,width)}
    return lines
}

// Align the type declarations without padding constraints or growing a line
// beyond the terminal. A very long identifier should not widen all other rows.
func sqliteAlignColumns(lines []string,width int){
    columnWidth:=0
    for pass:=0;pass<2;pass++{
        for i,line:=range lines{
            field,ok:=strings.CutPrefix(line,"  ")
            if !ok||field==""||strings.HasPrefix(field,"--")||strings.HasPrefix(field,"/*"){continue}
            name:=sqliteDDLToken(field)
            switch strings.ToUpper(name){case "PRIMARY","UNIQUE","FOREIGN","CONSTRAINT","CHECK":continue}
            if len(field)<=len(name)||field[len(name)]!=' '{continue}
            size:=uniseg.StringWidth(name)
            if pass==0{
                if size<=min(32,width/3){columnWidth=max(columnWidth,size)}
            }else if pad:=columnWidth-size;pad>0&&uniseg.StringWidth(line)+pad<=width{
                lines[i]="  "+name+strings.Repeat(" ",pad)+field[len(name):]
            }
        }
    }
}
