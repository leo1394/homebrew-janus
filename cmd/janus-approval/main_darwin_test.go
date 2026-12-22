package main

import (
    "net"
    "net/netip"
    "testing"
    "time"
)

func TestPrivateEndpoints(t *testing.T){
    cfg:=macConfig{Host:"MacBook",Domain:"mac.example.ts.net",Listen:"100.64.0.1:28443",PhoneIP:"100.64.0.2"}
    if _,_,err:=endpoints(cfg);err!=nil{t.Fatal(err)}
    for _,bad:=range []string{"0.0.0.0:28443","192.168.1.1:28443","100.64.0.1:0","100.64.0.2:28443"}{
        cfg.Listen=bad
        if _,_,err:=endpoints(cfg);err==nil{t.Fatal("accepted",bad)}
    }
    cfg.Listen="100.64.0.1:28443"
    cfg.PhoneIP="127.0.0.1"
    if _,_,err:=endpoints(cfg);err==nil{t.Fatal("non-Tailscale phone")}
}

func TestRejectUnknownPhone(t *testing.T){
    l,err:=net.Listen("tcp4","127.0.0.1:0")
    if err!=nil{t.Fatal(err)}
    defer l.Close()
    phone:=restricted{l,netip.MustParseAddr("100.64.0.2")}
    go func(){c,_:=phone.Accept();if c!=nil{c.Close();t.Error("accepted wrong phone")}}()
    c,err:=net.DialTimeout("tcp",l.Addr().String(),time.Second)
    if err!=nil{t.Fatal(err)}
    defer c.Close()
    c.SetReadDeadline(time.Now().Add(time.Second))
    var b [1]byte
    if _,err=c.Read(b[:]);err==nil||netTimeout(err){t.Fatal("unexpected response")}
}

func netTimeout(err error)bool{e,ok:=err.(net.Error);return ok&&e.Timeout()}
