package credentialmanager

import (
    "crypto/sha256"
    "encoding/json"
    "fmt"
    "io"
    "strings"
)

func ReadConfig(r io.Reader)(*Manager,error){
    var cfg struct{Host string;Devices []Device}
    dec:=json.NewDecoder(r)
    dec.DisallowUnknownFields()
    if dec.Decode(&cfg)!=nil||dec.Decode(new(any))!=io.EOF{return nil,denied}
    m:=&Manager{Host:cfg.Host,Devices:cfg.Devices}
    return m,m.Validate()
}

// A stale desktop policy cannot authorize a different target or revision.
func(d Device)Action()string{
    raw,_:=json.Marshal(d)
    return fmt.Sprintf("com.janus.ssh.%s.x%x",d.ID,sha256.Sum256(raw))
}

// All interpolated values are restricted to safe ASCII in Validate.
func(m *Manager)Policy()string{
    var s strings.Builder
    s.WriteString("<policyconfig>\n")
    for _,d:=range m.Devices{
        if d.Mode=="remote"{continue}
        fmt.Fprintf(&s,`  <action id="%s">
    <description>Janus SSH terminal for %s</description>
    <message>Authorize a full SSH terminal to %s (%s) for UID %d</message>
    <defaults>
      <allow_any>no</allow_any>
      <allow_inactive>no</allow_inactive>
      <allow_active>auth_self</allow_active>
    </defaults>
    <annotate key="org.freedesktop.policykit.owner">unix-user:janus-ssh</annotate>
  </action>
`,d.Action(),d.ID,d.Address(),d.ID,d.UID)
    }
    return s.String()+"</policyconfig>\n"
}

func(m *Manager)Unit()string{
    var s strings.Builder
    s.WriteString("[Service]\n")
    remote:=false
    for _,d:=range m.Devices{
        if d.Mode!="local"{remote=true}
        fmt.Fprintf(&s,"LoadCredentialEncrypted=ssh-%s:/etc/credstore.encrypted/janus-ssh-%s.cred\n",d.ID,d.ID)
    }
    if remote{
        s.WriteString("SupplementaryGroups=janus-approval\nLoadCredential=trusted-phone:/etc/janus-approval/trusted-phone\nLoadCredential=server.crt:/etc/janus-approval/server.crt\n")
    }
    return s.String()
}
