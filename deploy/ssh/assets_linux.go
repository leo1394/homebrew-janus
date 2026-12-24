package ssh

import _ "embed"

//go:embed janus-ssh.service
var Service []byte

//go:embed janus-ssh.socket
var Socket []byte
