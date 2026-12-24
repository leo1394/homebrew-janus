// Package linuxssh owns administrator changes to the Ubuntu SSH installation.
package linuxssh

import (
    "bytes"
    "errors"
    "fmt"
    "os"
    "path/filepath"
)

type change struct{
    path string
    data []byte // nil removes a managed file
    mode os.FileMode
}

func snapshot(path string)(change,error){
    old:=change{path:path}
    st,err:=os.Lstat(path)
    if os.IsNotExist(err){return old,nil}
    if err!=nil{return old,err}
    if !st.Mode().IsRegular()||st.Mode().Perm()&0022!=0||st.Size()>128<<20{return old,fmt.Errorf("unsafe Janus configuration: %s",path)}
    old.mode=st.Mode().Perm()
    old.data,err=os.ReadFile(path)
    return old,err
}

func(c change)write()error{
    if c.data==nil{
        if err:=os.Remove(c.path);err!=nil&&!os.IsNotExist(err){return err}
        return nil
    }
    file,err:=os.CreateTemp(filepath.Dir(c.path),".janus-")
    if err!=nil{return err}
    defer os.Remove(file.Name())
    defer file.Close()
    if _,err=file.Write(c.data);err!=nil{return err}
    if err=file.Chmod(c.mode);err!=nil{return err}
    if err=file.Sync();err!=nil{return err}
    if err=file.Close();err!=nil{return err}
    return os.Rename(file.Name(),c.path)
}

// Keep previous encrypted credentials until activation and verification succeed.
func apply(changes []change,activate,recoverService func()error)(err error){
    var undo []change
    defer func(){
        if err==nil||len(undo)==0{return}
        for i:=len(undo)-1;i>=0;i--{err=errors.Join(err,undo[i].write())}
        err=errors.Join(err,recoverService())
    }()
    for _,c:=range changes{
        old,e:=snapshot(c.path);if e!=nil{return e}
        if bytes.Equal(c.data,old.data)&&c.mode==old.mode{continue}
        if e=c.write();e!=nil{return e}
        undo=append(undo,old)
    }
    return activate()
}
