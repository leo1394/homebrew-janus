package download

import (
    "bytes"
    "context"
    "crypto/sha256"
    "fmt"
    "os"
    "testing"
)

// Seed a real interrupted transfer from an independently verified release file.
func TestPublishedResume(t *testing.T){
    path:=os.Getenv("JANUS_TEST_RESUME_FILE")
    if path==""{t.Skip("requires GitHub access and a local release archive")}
    full,err:=os.ReadFile(path)
    if err!=nil||len(full)<2{t.Fatal("cannot read fixture")}
    a:=Asset{URL:os.Getenv("JANUS_TEST_RESUME_URL"),Slot:"test",SHA256:fmt.Sprintf("%x",sha256.Sum256(full)),Size:int64(len(full)),Limit:32<<20}
    dir:=t.TempDir()
    half:=len(full)/2
    seeded:=transfer{asset:a,exchange:func(ctx context.Context,r request,receive func(response)error)error{
        return receive(response{status:200,length:a.Size,body:bytes.NewReader(full[:half])})
    }}
    if _,err=seeded.archive(t.Context(),dir);err==nil{t.Fatal("accepted a truncated archive")}
    resumed:=false
    live:=transfer{asset:a,exchange:func(ctx context.Context,r request,receive func(response)error)error{
        return runCurl(ctx,r,func(res response)error{
            if res.status==206&&r.offset==int64(half){resumed=true;t.Log("resumed",res.contentRange)}
            return receive(res)
        })
    }}
    data,err:=live.archive(t.Context(),dir)
    if err!=nil||!resumed||!bytes.Equal(data,full){t.Fatal("resume failed",err)}
}
