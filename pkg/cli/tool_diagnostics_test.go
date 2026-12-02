package cli

import (
    "strings"
    "sync"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/a2x"
)

// Bounded, in-memory inspection only; snapshots never contain terminal text.
type toolAcceptanceDiagnostics struct {
    mu sync.Mutex
    tail string
    Frames int
    Bytes int
    Exit bool
    ExitCode int
    PromptMarker bool
    ToolName bool
    Working bool
    ProviderError bool
}
func(d *toolAcceptanceDiagnostics)observe(e a2x.TerminalEvent){
    d.mu.Lock();defer d.mu.Unlock()
    if e.Exit{d.Exit=true;d.ExitCode=e.Code}
    d.Frames++;d.Bytes+=len(e.Data)
    d.tail+=string(e.Data);if len(d.tail)>16384{d.tail=d.tail[len(d.tail)-16384:]}
    d.PromptMarker=d.PromptMarker||strings.Contains(d.tail,"JANUS_TOOL_ACCEPT_")
    d.ToolName=d.ToolName||strings.Contains(d.tail,"janus_accept_gate")
    d.Working=d.Working||strings.Contains(d.tail,"Working")
    for _,category:=range []string{"No API key","Authentication failed","Rate limit","No models available"}{d.ProviderError=d.ProviderError||strings.Contains(d.tail,category)}
}
func(d *toolAcceptanceDiagnostics)snapshot()map[string]any{
    d.mu.Lock();defer d.mu.Unlock()
    return map[string]any{"frames":d.Frames,"bytes":d.Bytes,"terminalExit":d.Exit,"exitCode":d.ExitCode,"fixedPromptMarkerSeen":d.PromptMarker,"fixedToolNameSeen":d.ToolName,"workingTextSeen":d.Working,"knownProviderErrorSeen":d.ProviderError}
}
func TestToolAcceptanceDiagnosticsBounded(t *testing.T){
    d:=&toolAcceptanceDiagnostics{}
    d.observe(a2x.TerminalEvent{Data:[]byte(strings.Repeat("x",20000)+"JANUS_TOOL_ACCEPT_")})
    d.observe(a2x.TerminalEvent{Data:[]byte("1 janus_accept_gate Working"),Exit:true,Code:7})
    if len(d.tail)>16384||!d.PromptMarker||!d.ToolName||!d.Working||!d.Exit||d.ExitCode!=7{t.Fatal("metadata detection failed")}
    if _,ok:=d.snapshot()["tail"];ok{t.Fatal("content exposed")}
}
