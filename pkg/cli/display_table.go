package cli

import "github.com/leo1394/homebrew-janus/internal/terminal"

func displayTable(rows [][]string)string{return terminal.DisplayTable(rows)}
