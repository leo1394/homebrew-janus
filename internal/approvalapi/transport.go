package approvalapi

import "errors"

// Transport is a host policy, independent of the policy for approving a
// particular database. A host always has just one Gate per paired phone.
type Transport string

const (
    Private Transport = "private"
    RelayOnly Transport = "relay"
    Dual Transport = "dual"
)

func TransportPolicy(configured,origin string)(Transport,error){
    switch Transport(configured){
    case "":
        // Preserve the pre-policy opt-in made by installing a relay origin.
        if origin==""{return Private,nil}
        return Dual,nil
    case Private:
        return Private,nil
    case RelayOnly,Dual:
        if origin==""{return "",errors.New("missing relay origin")}
        return Transport(configured),nil
    default:
        return "",errors.New("invalid approval transport")
    }
}

