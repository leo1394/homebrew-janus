package relay

import (
    "strconv"
    "strings"
)

// No ticket, database address, invitation secret or phone routing capability crosses this boundary.
type Notice struct{
    Node []byte
    Ref string
    Time int64
    Signature []byte
}

func(n Notice)Message(origin,action string)[]byte{
    return []byte(strings.Join([]string{"janus-gateway-v1",origin,action,NodeID(n.Node),n.Ref,strconv.FormatInt(n.Time,10)},"|"))
}
