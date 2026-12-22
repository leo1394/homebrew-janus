package approvalplugin

import "errors"

var ErrAddress=errors.New("no notification address on an enabled approval transport; check janus approval transport show and configure --private-endpoint or --relay-origin with sudo janus approval transport set")
var ErrService=errors.New("cannot verify the notification address; start or update janus-approval and check janus approval transport show before setting --private-endpoint or --relay-origin")

var Missing=errors.New("APPROVAL_PLUGIN_REQUIRED: run janus plugin install remote-approval (sudo on Ubuntu)")
