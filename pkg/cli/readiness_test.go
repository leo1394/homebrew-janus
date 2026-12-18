package cli

import (
    "bytes"
    "context"
    "encoding/binary"
    "io"
    "net"
    "strings"
    "sync/atomic"
    "testing"
    "time"

    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func testGreeting()[]byte{
    data:=[]byte("\x0a8.0.40\x00\x01\x00\x00\x0012345678\x00\xff\xff\x21\x02\x00\xff\x81\x15")
    data=append(data,make([]byte,10)...)
    data=append(data,[]byte("abcdefghijkl\x00caching_sha2_password\x00")...)
    header:=make([]byte,4);binary.LittleEndian.PutUint32(header,uint32(len(data)))
    return append(header,data...)
}

func TestReadinessProtocolChecks(t *testing.T){
    for _,banner:=range []string{"SSH-2.0-OpenSSH_9.8\r\n","Welcome\r\nSSH-1.99-Server comment\n"}{
        if !sshBanner(strings.NewReader(banner)){t.Fatal("valid SSH identification refused")}
    }
    for _,banner:=range []string{"","SSH-2.0-\n","SSH-2.0-test","SSH-1.5-test\n","HTTP/1.1 200 OK\r\n",strings.Repeat("line\n",220)+"SSH-2.0-test\r\n"}{
        if sshBanner(strings.NewReader(banner)){t.Fatal("accepted invalid SSH identification")}
    }
    valid:=testGreeting()
    if !mysqlHandshake(bytes.NewReader(valid)){t.Fatal("valid greeting refused")}
    for _,bad:=range [][]byte{valid[:3],valid[:len(valid)-1],{255,255,255,0},[]byte("HTTP/1.1 200 OK\r\n")}{
        if mysqlHandshake(bytes.NewReader(bad)){t.Fatal("accepted invalid MySQL packet")}
    }
    for _,offset:=range []int{3,4,24,26}{
        packet:=bytes.Clone(valid);packet[offset]^=0xff
        if mysqlHandshake(bytes.NewReader(packet)){t.Fatal("accepted malformed greeting",offset)}
    }
}

func TestReadinessNoLogin(t *testing.T){
    for _,tc:=range []struct{protocol,response string;ok bool}{
        {"mysql",string(testGreeting()),true},{"mysql","",false},{"mysql","not a database",false},
        {"ssh","SSH-2.0-Example\r\n",true},{"ssh","",false},
        {"postgresql","S",true},{"postgresql","N",true},{"postgresql","SSH-2.0-test\r\n",false},{"postgresql","E",false},
    }{t.Run(tc.protocol,func(t *testing.T){
        l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer l.Close()
        received:=make(chan []byte,1)
        go func(){
            c,err:=l.Accept();if err!=nil{received<-nil;return};defer c.Close()
            c.SetDeadline(time.Now().Add(time.Second))
            var payload []byte
            if tc.protocol=="postgresql"{
                payload=make([]byte,8)
                if _,err:=io.ReadFull(c,payload);err!=nil{received<-nil;return}
            }
            if tc.response!=""{_,_=io.WriteString(c,tc.response)}
            more,_:=io.ReadAll(io.LimitReader(c,64))
            received<-append(payload,more...)
        }()
        ctx,cancel:=context.WithTimeout(context.Background(),250*time.Millisecond);defer cancel()
        target:=probeTarget{tc.protocol,"127.0.0.1",l.Addr().(*net.TCPAddr).Port}
        if got:=probeEndpoint(ctx,target);got!=tc.ok{t.Fatal("unexpected readiness",got)}
        var want []byte
        if tc.protocol=="postgresql"{want=[]byte{0,0,0,8,4,210,22,47}}
        select{
        case data:=<-received:if !bytes.Equal(data,want){t.Fatal("unexpected outbound probe bytes")}
        case <-time.After(2*time.Second):t.Fatal("probe connection was not closed")
        }
    })}
}

type liveMaster struct{janus.SSHRuntime}
func(liveMaster)Connected(context.Context,janus.Profile)(bool,error){return true,nil}

func TestConnectedDoesNotImplyReady(t *testing.T){
    l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{t.Fatal(err)};defer l.Close()
    go func(){c,err:=l.Accept();if err==nil{c.Close()}}()
    p:=janus.Profile{Host:"127.0.0.1",Port:l.Addr().(*net.TCPAddr).Port}
    rows,err:=networkDevices(context.Background(),[]janus.Profile{p},liveMaster{},database.Runtime{})
    if err!=nil||len(rows)!=1||rows[0].Connected==nil||!*rows[0].Connected||rows[0].Ready==nil||*rows[0].Ready{t.Fatal("local master masked failed remote probe",err)}
}

func TestReadinessDeduplicatesWithoutCaching(t *testing.T){
    rows:=[]janus.Profile{
        {Host:"DB.example",Port:22},{Host:"db.example",Port:22,Platform:"a2x",Type:"pi"},
        {Host:"db.example",Port:22,Platform:"database",Type:"mysql",User:"alice"},
        {Host:"db.example",Port:22,Platform:"database",Type:"mysql",User:"bob"},
        {Host:"db.example",Port:22,Platform:"database",Type:"postgresql"},
        {Host:"db.example",Port:2222},
    }
    for _,online:=range []bool{true,false}{
        var calls atomic.Int32
        ready:=probeDevices(context.Background(),rows,func(ctx context.Context,target probeTarget)bool{
            calls.Add(1)
            return online&&target.protocol=="mysql"
        })
        if calls.Load()!=4{t.Fatal("wrong probe count",calls.Load())}
        for i,v:=range ready{if v==nil||*v!=(online&&(i==2||i==3)){t.Fatal("incorrect result",i)}}
    }
}

func TestReadinessBoundedWork(t *testing.T){
    rows:=make([]janus.Profile,2000)
    for i:=range rows{rows[i]=janus.Profile{Host:"example.invalid",Port:i+1}}
    ctx,cancel:=context.WithCancel(context.Background());defer cancel()
    var calls atomic.Int32
    values:=probeDevices(ctx,rows,func(ctx context.Context,_ probeTarget)bool{
        if calls.Add(1)==readinessWorkers{cancel()}
        <-ctx.Done()
        return false
    })
    if calls.Load()!=readinessWorkers{t.Fatal("wrong concurrency bound",calls.Load())}
    for _,v:=range values{if v!=nil{t.Fatal("incomplete probe should be unknown")}}
}

func TestReadinessBudgetKeepsCompletedResults(t *testing.T){
    rows:=[]janus.Profile{{Host:"ready.example"},{Host:"slow.example"},{Host:"down.example"}}
    ctx,cancel:=context.WithTimeout(context.Background(),100*time.Millisecond);defer cancel()
    values:=probeDevices(ctx,rows,func(ctx context.Context,target probeTarget)bool{
        if target.host=="slow.example"{<-ctx.Done()}
        return target.host=="ready.example"
    })
    if values[0]==nil||!*values[0]||values[1]!=nil||values[2]==nil||*values[2]{t.Fatal("lost distinction between ready, unknown and failed")}
}
