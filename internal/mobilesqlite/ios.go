package mobilesqlite

import (
    "bufio"
    "context"
    "errors"
    "fmt"
    "net"
    "os/exec"
    "regexp"
    "strconv"
    "strings"
    "time"
)

var servicePort=regexp.MustCompile("can be reached at [^ ]+:([0-9]{1,5})")
var serviceAuth=regexp.MustCompile("(?:^|[[:space:]])authCode=([a-zA-Z0-9_=-]{8,256})/?(?:[[:space:]]|$)")

// Match the selected app's Bonjour service, but never dial its network host.
// Only usbmux on the selected UDID may supply the WebSocket.
func (s *Session) iosBridge(ctx context.Context)(string,error){
    if s.device.Preferred().Medium!="usb"{return "",nil}
    lookup,end:=context.WithTimeout(ctx,4*time.Second);defer end()
    cmd:=exec.CommandContext(lookup,"/usr/bin/dns-sd","-L",s.App,"_dartVmService._tcp","local.")
    pipe,err:=cmd.StdoutPipe();if err!=nil||cmd.Start()!=nil{return "",lost}
    defer func(){end();cmd.Wait()}()
    var port,auth string
    scanner:=bufio.NewScanner(pipe)
    for scanner.Scan(){
        line:=scanner.Text()
        if match:=servicePort.FindStringSubmatch(line);match!=nil{port=match[1]}
        if match:=serviceAuth.FindStringSubmatch(line);match!=nil{auth=match[1]}
        if port!=""&&auth!=""{break}
    }
    if port==""&&auth==""&&lookup.Err()!=nil{return "",errors.New("BRIDGE_DISCOVERY_TIMEOUT")}
    remote,err:=strconv.Atoi(port)
    if err!=nil||remote<1024||remote>65535||auth==""{return "",protocol}
    tool,err:=s.runtime.Tool("iproxy");if err!=nil{return "",errors.New("BRIDGE_UNAVAILABLE: iproxy is required for USB discovery")}
    listener,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{return "",lost}
    local:=listener.Addr().(*net.TCPAddr).Port
    listener.Close()
    proc:=exec.Command(tool,"-u",s.device.ID,"-l","-s","127.0.0.1",fmt.Sprintf("%d:%d",local,remote))
    if proc.Start()!=nil{return "",lost}
    done:=make(chan struct{})
    go func(){proc.Wait();close(done)}()
    s.shutdown=func(){proc.Process.Kill();<-done}
    select{
    case <-ctx.Done():return "",lost
    case <-done:return "",lost
    case <-time.After(300*time.Millisecond):
    }
    return fmt.Sprintf("ws://127.0.0.1:%d/%s/ws",local,strings.TrimSuffix(auth,"/")),nil
}
