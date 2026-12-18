package mobilesqlite

import (
    "crypto/sha256"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "syscall"

    "github.com/leo1394/homebrew-janus/internal/mobileapi"
)

// WorkerSHA256 is bound to the signed host executable at link time.
var WorkerSHA256 string

func loadWorker()([]byte,error){
    exe,err:=os.Executable();if err!=nil{return nil,unavailable}
    return readWorker(filepath.Join(filepath.Dir(filepath.Dir(exe)),mobileapi.Worker),WorkerSHA256)
}

func readWorker(path,digest string)([]byte,error){
    f,err:=os.OpenFile(path,os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if err!=nil{return nil,unavailable};defer f.Close()
    st,err:=f.Stat();if err!=nil||!st.Mode().IsRegular()||st.Size()<=0||st.Size()>16<<20{return nil,unavailable}
    data,err:=io.ReadAll(io.LimitReader(f,16<<20))
    if err!=nil||fmt.Sprintf("%x",sha256.Sum256(data))!=digest{return nil,unavailable}
    return data,nil
}
