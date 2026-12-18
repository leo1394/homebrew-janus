package sqlresult

import (
    "bufio"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "strings"

    "github.com/rivo/uniseg"
    "golang.org/x/term"
    "unicode"
)

func Print(out io.Writer,r Result,mode string)error{
    return PrintCommand(out,r,mode,"")
}

func Fields(fields ...string)[]Cell{
    row:=make([]Cell,len(fields))
    for i,v:=range fields{row[i]=Cell{Type:"text",Value:v}}
    return row
}

func PrintCommand(out io.Writer,r Result,mode,dot string)error{
    if mode=="json"{return json.NewEncoder(out).Encode(r)}
    width:=100
    if f,ok:=out.(*os.File);ok{
        if cols,_,err:=term.GetSize(int(f.Fd()));err==nil&&cols>0{width=cols}
    }
    switch dot{
    case ".schema":
        if len(r.Rows)>0{return sqliteSchema(out,r,width,mode=="vertical")}
    case ".columns",".indexes":
        r=sqliteMetadata(r)
    }
    return renderSQLite(out,r,width,mode=="vertical",dot!="")
}

// Keep raw PRAGMA results intact for SQL queries and JSON consumers.
func sqliteMetadata(r Result)Result{
    labels:=map[string]string{"cid":"ID","name":"Name","type":"Type","notnull":"Not null","dflt_value":"Default","pk":"PK",
        "seq":"Seq","unique":"Unique","origin":"Origin","partial":"Partial"}
    columns:=append([]string(nil),r.Columns...)
    for i,key:=range r.Columns{
        if label:=labels[key];label!=""{columns[i]=label}
    }
    rows:=make([][]Cell,len(r.Rows))
    for i,row:=range r.Rows{
        rows[i]=append([]Cell(nil),row...)
        if len(row)!=len(columns){continue}
        for j,cell:=range row{
            var label string
            switch r.Columns[j]{
            case "notnull","unique","partial":
                switch cell.Value{case "0":label="NO";case "1":label="YES"}
            case "origin":
                switch cell.Value{case "c":label="INDEX";case "u":label="UNIQUE";case "pk":label="PRIMARY KEY"}
            }
            if label!=""{rows[i][j]=Cell{Type:"text",Value:label}}
        }
    }
    r.Columns=columns;r.Rows=rows
    return r
}

var sqliteWhitespace=strings.NewReplacer("\r","\\r","\n","\\n","\t","\\t")

func Text(value string)string{
    return strings.Map(func(r rune)rune{if unicode.IsControl(r)||unicode.In(r,unicode.Cf){return -1};return r},sqliteWhitespace.Replace(value))
}

func sqliteCell(cell Cell)string{
    switch cell.Type{
    case "null":return "NULL"
    case "blob":return fmt.Sprintf("BLOB(%d) %s",cell.Size,Text(cell.Value))
    default:return Text(cell.Value)
    }
}

func renderSQLite(out io.Writer,r Result,width int,vertical,metadata bool)error{
    w:=bufio.NewWriter(out)
    if len(r.Columns)==0{
        fmt.Fprintf(w,"Query OK, %d %s affected\n",r.Changes,sqliteRows(r.Changes))
        return w.Flush()
    }
    if len(r.Rows)>0{
        names:=make([]string,len(r.Columns))
        widths:=make([]int,len(names))
        for i,col:=range r.Columns{
            names[i]=Text(col)
            widths[i]=uniseg.StringWidth(names[i])
        }
        rows:=make([][]string,len(r.Rows))
        for i,row:=range r.Rows{
            if len(row)!=len(names){return errors.New("invalid SQLite result column count")}
            rows[i]=make([]string,len(row))
            for j,cell:=range row{
                rows[i][j]=sqliteCell(cell)
                widths[j]=max(widths[j],uniseg.StringWidth(rows[i][j]))
            }
        }
        // Each column adds two spaces and a separator to the left border.
        total:=1
        for _,n:=range widths{total+=n+3}
        // Keep metadata comparable when only one long name or default value
        // would force every field in the listing into a separate vertical row.
        wrap:=-1
        if metadata&&!vertical&&total>width{
            widest:=0
            for i,n:=range widths{if n>widths[widest]{widest=i}}
            available:=widths[widest]-(total-width)
            if available>=max(12,uniseg.StringWidth(names[widest]))&&widths[widest]<=6*available{
                widths[widest]=available
                wrap=widest
            }
        }
        if vertical||total>width&&wrap<0{
            sqliteVertical(w,names,rows,width)
        }else{
            sqliteGrid(w,names,rows,widths,r.Rows,wrap)
        }
    }
    return sqliteSummary(w,r)
}

func sqliteSummary(w *bufio.Writer,r Result)error{
    if n:=int64(len(r.Rows));n>0{
        fmt.Fprintf(w,"%d %s in set\n",n,sqliteRows(n))
    }else if !r.Truncated{fmt.Fprintln(w,"Empty set")}
    if r.Truncated{fmt.Fprintln(w,"Result truncated (500 rows or 2 MiB)")}
    return w.Flush()
}

func sqliteRows(n int64)string{
    if n==1{return "row"}
    return "rows"
}

func sqliteGrid(w *bufio.Writer,names []string,rows [][]string,widths []int,cells [][]Cell,wrap int){
    var border strings.Builder
    border.WriteByte('+')
    for _,n:=range widths{
        border.WriteString(strings.Repeat("-",n+2))
        border.WriteByte('+')
    }
    line:=func(values []string,types []Cell){
        w.WriteByte('|')
        for i,value:=range values{
            padding:=strings.Repeat(" ",widths[i]-uniseg.StringWidth(value))
            w.WriteByte(' ')
            if types!=nil&&(types[i].Type=="integer"||types[i].Type=="float"){
                w.WriteString(padding)
                w.WriteString(value)
            }else{
                w.WriteString(value)
                w.WriteString(padding)
            }
            w.WriteString(" |")
        }
        w.WriteByte('\n')
    }
    fmt.Fprintln(w,border.String())
    line(names,nil)
    fmt.Fprintln(w,border.String())
    previousWrapped:=false
    for i,row:=range rows{
        wrapped:=wrap>=0&&uniseg.StringWidth(row[wrap])>widths[wrap]
        if i>0&&(wrapped||previousWrapped){fmt.Fprintln(w,border.String())}
        previousWrapped=wrapped
        if !wrapped{line(row,cells[i]);continue}
        sqliteSegments(row[wrap],widths[wrap],func(part string){
            row[wrap]=part
            line(row,cells[i])
            row=make([]string,len(names))
        })
    }
    fmt.Fprintln(w,border.String())
}

func sqliteVertical(w *bufio.Writer,names []string,rows [][]string,width int){
    width=max(4,width)
    labelWidth:=0
    for _,name:=range names{labelWidth=max(labelWidth,uniseg.StringWidth(name))}
    labelWidth=min(labelWidth,width/2)
    indent:=strings.Repeat(" ",labelWidth+2)
    for i,row:=range rows{
        sqliteRowTitle(w,i+1,width)
        for j,value:=range row{
            name:=names[j]
            if n:=uniseg.StringWidth(name);n>labelWidth{
                sqliteWrapped(w,name+":",width,"")
                w.WriteString(indent)
            }else{
                w.WriteString(strings.Repeat(" ",labelWidth-n))
                w.WriteString(name)
                w.WriteString(": ")
            }
            sqliteWrapped(w,value,width-len(indent),indent)
        }
    }
}

func sqliteRowTitle(w *bufio.Writer,row,width int){
    title:=fmt.Sprintf("%d. row",row)
    stars:=strings.Repeat("*",min(27,max(0,(width-len(title)-2)/2)))
    fmt.Fprintf(w,"%s %s %s\n",stars,title,stars)
}

// Wrap only at grapheme boundaries and keep continuation lines under the value.
func sqliteWrapped(w *bufio.Writer,value string,limit int,indent string){
    prefix:=""
    sqliteSegments(value,limit,func(part string){
        w.WriteString(prefix);w.WriteString(part);w.WriteByte('\n')
        prefix=indent
    })
}

func sqliteSegments(value string,limit int,emit func(string)){
    start,used:=0,0
    g:=uniseg.NewGraphemes(value)
    for g.Next(){
        n:=g.Width()
        if used>0&&used+n>limit{
            end,_:=g.Positions()
            emit(value[start:end])
            start=end;used=0
        }
        used+=n
    }
    emit(value[start:])
}
