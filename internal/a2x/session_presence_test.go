package a2x

import (
    "encoding/json"
    "testing"
)

func TestSessionAttachmentPresence(t *testing.T){
    for _,raw:=range []string{`{"id":"s"}`,`{"id":"s","attachmentCount":0,"terminalAttached":false}`,`{"id":"s","attachmentCount":2,"terminalAttached":true}`} {
        var session Session;if err:=json.Unmarshal([]byte(raw),&session);err!=nil{t.Fatal(err)}
        encoded,err:=json.Marshal(session);if err!=nil{t.Fatal(err)}
        var input,output map[string]any;json.Unmarshal([]byte(raw),&input);json.Unmarshal(encoded,&output)
        for _,key:=range []string{"attachmentCount","terminalAttached"}{want,present:=input[key];got,exists:=output[key];if present!=exists||want!=got{t.Fatalf("%s presence/value changed: %s",key,encoded)}}
    }
}
