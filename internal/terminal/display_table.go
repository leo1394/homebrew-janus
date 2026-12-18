package terminal

import (
    "strings"

    "github.com/rivo/uniseg"
)

// Pad plain cells by terminal columns, not rune count. Apply colours afterwards.
func DisplayTable(rows [][]string)string{
    var widths []int
    for _,row:=range rows{for col,cell:=range row{
        if col>=len(widths){widths=append(widths,0)}
        if n:=uniseg.StringWidth(cell);n>widths[col]{widths[col]=n}
    }}
    var out strings.Builder
    for _,row:=range rows{for col,cell:=range row{
        out.WriteString(cell)
        if col<len(row)-1{out.WriteString(strings.Repeat(" ",widths[col]-uniseg.StringWidth(cell)+2))}
    };out.WriteByte('\n')}
    return out.String()
}
