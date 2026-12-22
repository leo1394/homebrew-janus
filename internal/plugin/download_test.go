//go:build darwin && !janus_no_plugins

package plugin

import (
    "crypto/sha256"
    "fmt"
    "os"
    "testing"

    "github.com/leo1394/homebrew-janus/internal/download"
)

// Optional release smoke check. Never install an asset or touch the user's store.
func TestPublishedMobileDownload(t *testing.T){
    if os.Getenv("JANUS_TEST_MOBILE_DOWNLOAD")!="1"{t.Skip("requires GitHub network access")}
    a,err:=latest(t.Context());if err!=nil{t.Fatal(err)}
    t.Setenv("HOME",t.TempDir())
    data,err:=download.Archive(t.Context(),a.archive(),os.Stderr);if err!=nil{t.Fatal(err)}
    if fmt.Sprintf("%x",sha256.Sum256(data))!=a.Digest{t.Fatal("unexpected plugin SHA-256")}
    t.Logf("verified Janus Mobile Devices %s (%d bytes)",a.Version,len(data))
}
