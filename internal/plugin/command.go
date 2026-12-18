//go:build darwin && !janus_no_plugins

package plugin

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "os"
    "path/filepath"
    "runtime"
    "strings"
    "time"

    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/spf13/cobra"
    "golang.org/x/term"
)

type asset struct{Version,URL,Digest string;Size int}

func get(ctx context.Context,url string,limit int)([]byte,error){
    client:=http.Client{Timeout:60*time.Second,CheckRedirect:func(req *http.Request,via []*http.Request)error{
        if len(via)>4||req.URL.Scheme!="https"||!strings.HasSuffix(req.URL.Hostname(),".githubusercontent.com"){return invalid}
        return nil
    }}
    req,e:=http.NewRequestWithContext(ctx,http.MethodGet,url,nil);if e!=nil{return nil,e}
    resp,e:=client.Do(req)
    if e!=nil{return nil,errors.New("mobile plugin download unavailable; check network access to GitHub")}
    defer resp.Body.Close()
    if resp.StatusCode!=http.StatusOK{return nil,fmt.Errorf("mobile plugin download failed (HTTP %d)",resp.StatusCode)}
    data,e:=io.ReadAll(io.LimitReader(resp.Body,int64(limit)+1))
    if e!=nil||len(data)>limit{return nil,invalid}
    return data,nil
}

// Resolve only official, stable release assets. Never execute PATH plugins.
func latest(ctx context.Context)(asset,error){
    data,e:=get(ctx,"https://api.github.com/repos/leo1394/homebrew-janus/releases/latest",1<<20)
    if e!=nil{return asset{},e}
    return parseRelease(data)
}

func parseRelease(data []byte)(asset,error){
    var release struct{
        Tag string `json:"tag_name"`
        Prerelease,Draft bool
        Assets []struct{Name,Digest string;Size int}
    }
    if json.Unmarshal(data,&release)!=nil||release.Prerelease||release.Draft||!strings.HasPrefix(release.Tag,"v")||!stable.MatchString(release.Tag[1:]){return asset{},invalid}
    suffix:="_darwin_"+map[string]string{"arm64":"arm64","amd64":"x86_64"}[runtime.GOARCH]+".tar.gz"
    var selected asset
    for _,a:=range release.Assets{
        v:=strings.TrimSuffix(strings.TrimPrefix(a.Name,"janus-mobile_"),suffix)
        if !stable.MatchString(v)||a.Name!="janus-mobile_"+v+suffix{continue}
        digest,ok:=strings.CutPrefix(a.Digest,"sha256:")
        if a.Size<=0||a.Size>maxArchive{return asset{},invalid}
        if !ok||len(digest)!=64{return asset{},invalid}
        if selected.Version!=""{return asset{},invalid}
        selected=asset{v,metadata.Repository+"/releases/download/"+release.Tag+"/"+a.Name,digest,a.Size}
    }
    if selected.Version!=""{return selected,nil}
    return asset{},errors.New("no official mobile plugin for this host in the latest stable release")
}

func interactive(cmd *cobra.Command,c mobileapi.Call)bool{
    if c.JSON||cmd.Hidden||cmd.Name()=="remove"||cmd.Name()=="disconnect"||cmd.Name()=="rename"{return false}
    for _,key:=range []string{"CI","JANUS_NONINTERACTIVE","CODEX_THREAD_ID","CODEX_CI","CLAUDECODE","CURSOR_AGENT","OPENCODE","PI_CODING_AGENT_DIR","KIMI_CODE","CODEBUDDY","AGENT"}{
        if os.Getenv(key)!=""{return false}
    }
    for _,stream:=range []any{cmd.InOrStdin(),cmd.OutOrStdout(),cmd.ErrOrStderr()}{
        f,ok:=stream.(*os.File);if !ok||!term.IsTerminal(int(f.Fd())){return false}
    }
    return true
}
func (m *Manager)install(cmd *cobra.Command,upgrade,ask bool)error{
    if !supported(){return unsupported}
    if upgrade{if _,e:=m.read();e!=nil{return e}}
    a,e:=m.latest(cmd.Context())
    if e!=nil{if ask{return fmt.Errorf("%w (%v)",missing,e)};return e}
    if ask{
        fmt.Fprintf(cmd.ErrOrStderr(),"Install Janus Mobile %s (macOS %s, %.2f MiB)? [y/N] ",a.Version,runtime.GOARCH,float64(a.Size)/(1<<20))
        answer,e:=bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
        if e!=nil||!strings.EqualFold(strings.TrimSpace(answer),"y")&&!strings.EqualFold(strings.TrimSpace(answer),"yes"){return missing}
    }
    data,e:=get(cmd.Context(),a.URL,a.Size);if e!=nil{return e}
    if e=m.activate(cmd,a,data,upgrade);e!=nil{return e}
    fmt.Fprintln(cmd.ErrOrStderr(),"Installed Janus Mobile",a.Version)
    return nil
}

func (m *Manager)manage(cmd *cobra.Command,action string)error{
    if !supported(){return unsupported}
    if action=="install"||action=="upgrade"{return m.install(cmd,action=="upgrade",false)}
    if action=="list"||action=="info"{
        s,e:=m.read()
        if errors.Is(e,missing){fmt.Fprintf(cmd.OutOrStdout(),"mobile  not installed  darwin/%s  janus plugin install mobile\n",runtime.GOARCH);return nil}
        if e!=nil{return e}
        v:=s.Current
        compatible:=v.Protocol==mobileapi.Protocol&&v.Arch==runtime.GOARCH
        fmt.Fprintf(cmd.OutOrStdout(),"mobile  %s  darwin/%s  protocol %d  compatible=%t\n",v.Version,v.Arch,v.Protocol,compatible)
        return nil
    }
    unlock,e:=m.lock();if e!=nil{return e};defer unlock()
    if action=="remove"{
        e=os.Remove(filepath.Join(m.dir,"current.json"));if e!=nil&&!os.IsNotExist(e){return e}
        m.prune(state{})
        fmt.Fprintln(cmd.OutOrStdout(),"Mobile plugin removed. Device history and SQLite registrations retained.")
        return nil
    }
    s,e:=m.read();if e!=nil{return e}
    if s.Previous.Directory==""{return errors.New("no previous mobile version available")}
    f,e:=m.verified(s.Previous);if e!=nil{return e};defer f.Close()
    if e=handshake(cmd,f,s.Previous);e!=nil{return e}
    return m.write(state{Current:s.Previous,Previous:s.Current})
}
