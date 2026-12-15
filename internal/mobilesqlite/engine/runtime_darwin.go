package engine

import (
    db "github.com/ncruces/go-sqlite3"
    "github.com/tetratelabs/wazero"
)

// A hardened Janus binary has no JIT entitlement. Interpreting SQLite keeps
// code signing protections intact on both Apple Silicon and Intel.
func init(){
    db.RuntimeConfig=wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(4096)
}
