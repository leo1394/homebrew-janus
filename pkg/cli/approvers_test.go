package cli

import (
    "bytes"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/store"
)

func TestApproverLocalDisplayNames(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    first,second:=strings.Repeat("ab",32),strings.Repeat("cd",32)
    var response policyResponse
    if err:=json.Unmarshal([]byte(`{"phoneDetails":[{"fingerprint":"`+first+`","endpoint":"gateway","primary":true}]}`),&response);err!=nil{t.Fatal(err)}
    phones:=response.PhoneDetails
    var out bytes.Buffer
    show:=func(args ...string)string{
        t.Helper();out.Reset()
        if err:=renderApprovers(&out,s,phones,args);err!=nil{t.Fatal(err)}
        return out.String()
    }
    initial:=show()
    want:=displayTable([][]string{{"ROLE","ENDPOINT","FINGERPRINT","LABEL"},{"Primary","gateway",first[:16],"—"}})
    if initial!=want{t.Fatal(initial)}
    if _,err:=os.Stat(s.Root);!os.IsNotExist(err){t.Fatal("listing created state")}
    if !strings.HasSuffix(show(strings.ToUpper(first[:16]),"工作 iPhone"),"工作 iPhone\n"){t.Fatal(out.String())}
    phones[0].Endpoint="100.64.0.1"
    phones=append(phones,approverInfo{Fingerprint:second,Endpoint:"100.64.0.2"})
    got:=show()
    want=displayTable([][]string{{"ROLE","ENDPOINT","FINGERPRINT","LABEL"},{"Primary","100.64.0.1",first[:16],"工作 iPhone"},{"Secondary","100.64.0.2",second[:16],"—"}})
    if got!=want{t.Fatal(got)}
    if strings.Contains(got,first)||strings.Count(got,"工作 iPhone")!=1{t.Fatal(got)}
    for _,args:=range [][]string{{"gateway","name"},{first[:12],"name"},{first,"bad\x1b[2J"},{first,"bad\u202e"},{first,"  "}}{
        if renderApprovers(&out,s,phones,args)==nil{t.Fatal("invalid label accepted",args)}
    }
    phones[0].Fingerprint=first[:16]+strings.Repeat("ef",24)
    if strings.Contains(show(),"工作 iPhone"){t.Fatal("different key inherited label")}
    phones[0].Fingerprint=first
    if !strings.Contains(show(first,"new name"),"new name"){t.Fatal("rename failed")}
    if strings.Contains(show(first[:16]),"new name")||strings.Contains(show(),"new name"){t.Fatal("label not cleared")}
    if _,err:=os.Stat(filepath.Join(s.Root,"devices.json"));!os.IsNotExist(err){t.Fatal("label modified device registry")}
}

func TestApproverAmbiguousShortFingerprint(t *testing.T){
    s:=store.Store{Root:filepath.Join(t.TempDir(),"base")}
    prefix:=strings.Repeat("aa",8)
    phones:=[]approverInfo{{Fingerprint:prefix+strings.Repeat("b",48)},{Fingerprint:prefix+strings.Repeat("c",48)}}
    var out bytes.Buffer
    if err:=renderApprovers(&out,s,phones,[]string{prefix,"wrong"});err==nil{t.Fatal("ambiguous key accepted")}
    if err:=renderApprovers(&out,s,phones,[]string{phones[1].Fingerprint,"Office"});err!=nil{t.Fatal(err)}
    if !strings.Contains(out.String(),phones[0].Fingerprint)||!strings.Contains(out.String(),phones[1].Fingerprint){t.Fatal(out.String())}
}
