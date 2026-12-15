//go:build janus_android_worker

package mobilesqlite

import _ "embed"

//go:embed worker-arm64.bin
var embedded []byte

func init(){worker=embedded}
