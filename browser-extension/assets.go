package browserextension

import "embed"

// Files contains the reviewed extension, so native packages can export the
// matching extension without downloading executable browser code.
//go:embed manifest.json background.js form.js popup.html popup.js popup.css icon.png
var Files embed.FS
