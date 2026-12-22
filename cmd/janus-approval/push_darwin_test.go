package main

import (
    "fmt"
    "strings"
    "testing"
    "time"
)

func TestMacSigner(t *testing.T){
    count:=0
    signer:=func(message string)([]byte,error){
        count++
        if len(strings.Split(message,"."))!=2{t.Fatal("signing input")}
        return make([]byte,64),nil
    }
    p,err:=newMacPush("com.example.test","AAAAAAAAAA","BBBBBBBBBB",signer)
    if err!=nil||p.host!="api.sandbox.push.apple.com"||!p.authorize(time.Now())||!p.authorize(time.Now())||count!=1{t.Fatal("macOS signer")}
    p.sign=func(string)([]byte,error){return nil,fmt.Errorf("locked")}
    if p.authorize(time.Now().Add(time.Hour)){t.Fatal("accepted unavailable signer")}
}
