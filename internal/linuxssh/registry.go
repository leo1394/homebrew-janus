package linuxssh

import (
    "encoding/json"
    "errors"
    "fmt"
    "strconv"

    cm "github.com/leo1394/homebrew-janus/internal/credentialmanager"
)

type registry struct{
    Host string
    Devices []cm.Device
}

func(r registry)find(e cm.Endpoint,uid uint32)(int,error){
    for i,d:=range r.Devices{
        if d.Endpoint!=e{continue}
        if d.UID!=uid{return -1,errors.New("this SSH target belongs to another account")}
        return i,nil
    }
    return -1,nil
}

func(r registry)settings()([]byte,string,string,error){
    m:=cm.Manager{Host:r.Host,Devices:r.Devices}
    if len(r.Devices)>0{
        if err:=m.Validate();err!=nil{return nil,"","",err}
    }
    data,err:=json.Marshal(r)
    return data,m.Unit(),m.Policy(),err
}

func(r *registry)update(op string,d cm.Device)error{
    i,err:=r.find(d.Endpoint,d.UID);if err!=nil{return err}
    if op=="add"{
        if i>=0{return errors.New("SSH target already registered")}
        r.Devices=append(r.Devices,d)
    }else{
        if i<0{return errors.New("SSH target is not registered")}
        current:=r.Devices[i]
        switch op{
        case "remove":r.Devices=append(r.Devices[:i],r.Devices[i+1:]...)
        case "rotate","policy":
            if op=="policy"{current.Mode=d.Mode}
            rev,e:=strconv.ParseUint(current.Revision,10,63)
            if e!=nil{return fmt.Errorf("cannot increment SSH revision %q",current.Revision)}
            current.Revision=strconv.FormatUint(rev+1,10)
            r.Devices[i]=current
        default:return errors.New("unknown SSH operation")
        }
    }
    _,_,_,err=r.settings()
    return err
}
