package cli

import (
    "bufio"
    "bytes"
    "context"
    "encoding/binary"
    "errors"
    "io"
    "net"
    "strconv"
    "strings"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

const (
    readinessWorkers = 8
    readinessTimeout = time.Second
    readinessBudget = 1500*time.Millisecond
)

// A probe is independent of login, database, TLS policy and local master.
// A2X and terminal devices on the same SSH endpoint share one banner read.
type probeTarget struct{protocol,host string;port int}

func readinessTarget(p janus.Profile)probeTarget{
    protocol:="ssh"
    if p.IsNetworkDatabase(){protocol=p.Type}
    return probeTarget{protocol,strings.ToLower(p.Host),p.Port}
}

func networkDevices(parent context.Context,rows []janus.Profile,ssh janus.SSHRuntime,db database.Runtime)([]janus.Device,error){
    result:=make([]janus.Device,len(rows))
    if len(rows)==0{return result,nil}
    ctx,cancel:=context.WithTimeout(parent,readinessBudget);defer cancel()
    ready:=make(chan []*bool,1)
    go func(){ready<-probeDevices(ctx,rows,probeEndpoint)}()
    // Check local reuse while the probes wait for the network. A reusable
    // master alone cannot tell us whether a new connection would work.
    for i,p:=range rows{
        result[i]=janus.Device{ID:displayID(p.ID),Name:p.Name,Platform:p.DevicePlatform(),Type:p.DeviceType()}
        if ctx.Err()!=nil{continue}
        var live bool
        var err error
        if p.IsNetworkDatabase(){live,err=db.Connected(ctx,p)}else{live,err=ssh.Connected(ctx,p)}
        if ctx.Err()!=nil||errors.Is(err,context.DeadlineExceeded){continue}
        if err!=nil{
            cancel()
            <-ready
            return nil,err
        }
        result[i].Connected=&live
    }
    for i,value:=range <-ready{result[i].Ready=value}
    return result,parent.Err()
}

func probeDevices(ctx context.Context,rows []janus.Profile,probe func(context.Context,probeTarget)bool)[]*bool{
    type job struct{target probeTarget;ready *bool}
    unique:=make(map[probeTarget]*job)
    order:=make([]*job,len(rows))
    queue:=make(chan *job,len(rows))
    for i,p:=range rows{
        key:=readinessTarget(p)
        if unique[key]==nil{
            unique[key]=&job{target:key}
            queue<-unique[key]
        }
        order[i]=unique[key]
    }
    close(queue)
    deadline,bounded:=ctx.Deadline()
    var workers sync.WaitGroup
    for range min(readinessWorkers,len(unique)){
        workers.Go(func(){
            for item:=range queue{
                if ctx.Err()!=nil{return}
                attempt,cancel:=context.WithTimeout(ctx,readinessTimeout)
                ok:=probe(attempt,item.target)
                cancel()
                // A shared deadline can cut a queued job short. Leave its
                // result unknown instead of reporting a network failure.
                if ctx.Err()!=nil||(bounded&&!time.Now().Before(deadline)){return}
                item.ready=&ok
            }
        })
    }
    workers.Wait()
    values:=make([]*bool,len(rows))
    for i,item:=range order{values[i]=item.ready}
    return values
}

func probeEndpoint(ctx context.Context,target probeTarget)bool{
    deadline,ok:=ctx.Deadline();if !ok{return false}
    conn,err:=(&net.Dialer{}).DialContext(ctx,"tcp",net.JoinHostPort(target.host,strconv.Itoa(target.port)))
    if err!=nil{return false}
    defer conn.Close()
    if err:=conn.SetDeadline(deadline);err!=nil{return false}
    stop:=context.AfterFunc(ctx,func(){conn.Close()});defer stop()
    switch target.protocol{
    case "ssh":return sshBanner(conn)
    case "mysql":return mysqlHandshake(conn)
    case "postgresql":return postgresSSLResponse(conn)
    }
    return false
}

// Limit both identification length and the total pre-banner text.
func sshBanner(r io.Reader)bool{
    reader:=bufio.NewReaderSize(io.LimitReader(r,1024),256)
    for{
        line,err:=reader.ReadSlice('\n');if err!=nil{return false}
        if !bytes.HasPrefix(line,[]byte("SSH-")){continue}
        if len(line)>255{return false}
        line=bytes.TrimSuffix(line[:len(line)-1],[]byte("\r"))
        version,rest,ok:=bytes.Cut(line[4:],[]byte("-"))
        if !ok||(string(version)!="2.0"&&string(version)!="1.99"){return false}
        software,_,_:=bytes.Cut(rest,[]byte(" "))
        for _,b:=range software{if b<33||b>126{return false}}
        return len(software)>0
    }
}

// MySQL sends HandshakeV10 first. Read a bounded, complete sequence-zero
// packet and check the version terminator, filler and protocol 4.1 flag.
func mysqlHandshake(r io.Reader)bool{
    var header [4]byte
    if _,err:=io.ReadFull(r,header[:]);err!=nil{return false}
    size:=binary.LittleEndian.Uint32(header[:]) // high byte is the sequence ID
    if size<34||size>1024{return false}
    packet:=make([]byte,size)
    if _,err:=io.ReadFull(r,packet);err!=nil||packet[0]!=10{return false}
    end:=bytes.IndexByte(packet,0)
    if end<2||len(packet)-end-1<31{return false}
    fields:=packet[end+1:]
    return fields[12]==0&&binary.LittleEndian.Uint16(fields[13:15])&0x0200!=0
}

func postgresSSLResponse(conn io.ReadWriter)bool{
    // SSLRequest is the only outbound payload. Both S and N identify a
    // PostgreSQL endpoint. Neither response starts a login or TLS handshake.
    request:=[8]byte{0,0,0,8,4,210,22,47}
    if n,err:=conn.Write(request[:]);err!=nil||n!=len(request){return false}
    var reply [2]byte
    n,_:=conn.Read(reply[:])
    return n==1&&(reply[0]=='S'||reply[0]=='N')
}
