package mobilesqlite

import (
    "context"
    "errors"
    "fmt"
    "os/exec"
    "strings"
    "time"
)

// A generic debuggable app has made no statement about external writes. Only
// a manifest that explicitly opts this database into independent DML qualifies.
func (s *Session) WriteAllowed()bool{
    return !s.Locked&&s.Provider=="android"&&s.Active.native!=nil&&s.Active.NativeWrite&&s.generation!=""
}

func (s *Session) checkGrant(ctx context.Context)error{
    m,err:=s.readManifest(ctx);if err!=nil{return err}
    if m.Generation!=s.generation{return changed}
    for _,e:=range m.Databases{
        if e.ID==s.Database&&e.Identity==s.Identity&&e.Native==s.Active.native.Name&&e.NativeWrite&&e.Live{return nil}
    }
    return denied
}

func (s *Session) Writable()bool{return s.writable}
func (s *Session) ReadOnly(){s.writable=false}

func (s *Session) RequestWrite(ctx context.Context)error{
    s.ReadOnly()
    if !s.WriteAllowed(){return errors.New("READ_ONLY: provider has no approved write capability")}
    ctx,cancel:=context.WithTimeout(ctx,time.Minute);defer cancel()
    if err:=s.checkGrant(ctx);err!=nil{return err}
    message:=fmt.Sprintf("Allow individual INSERT, UPDATE and DELETE statements, including all rows?\n%s (%s)\n%s · Android user %s\n%s · %s\nIndependent SQLite connection. Expires after 15 minutes of inactivity.",s.Device,s.Mobile,s.App,s.User,s.Database,s.Name)
    script:="on run argv\nreturn button returned of (display dialog (item 1 of argv) with title \"Janus SQLite\" buttons {\"Cancel\",\"Allow writes\"} default button \"Cancel\" cancel button \"Cancel\" with icon caution giving up after 55)\nend run"
    data,err:=exec.CommandContext(ctx,"/usr/bin/osascript","-e",script,"--",message).Output()
    if err!=nil||strings.TrimSpace(string(data))!="Allow writes"{return errors.New("APPROVAL_CANCELLED")}
    if err=s.verify(ctx);err!=nil{return err}
    if err=s.checkGrant(ctx);err!=nil{return err}
    s.writable=true
    return nil
}
