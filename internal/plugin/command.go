//go:build darwin && !janus_no_plugins

package plugin

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "crypto/sha256"
    "os"
    "path/filepath"
    "runtime"
    "strings"

    "github.com/leo1394/homebrew-janus/internal/download"
    "github.com/leo1394/homebrew-janus/internal/metadata"
    "github.com/leo1394/homebrew-janus/internal/mobileapi"
    "github.com/leo1394/homebrew-janus/internal/upgrade"
    "github.com/spf13/cobra"
    "golang.org/x/term"
)

type asset struct{Version,URL,Digest string;Size int}

func(a asset)archive()download.Asset{
    return download.Asset{URL:a.URL,SHA256:a.Digest,Size:int64(a.Size),Limit:maxArchive,Slot:"janus-mobile-"+runtime.GOARCH,Label:"Janus Mobile Devices "+a.Version}
}

// Resolve only official, stable release assets. Never execute PATH plugins.
func latest(ctx context.Context)(asset,error){
    data,e:=download.Metadata(ctx,download.PluginURL())
    if e!=nil{return asset{},fmt.Errorf("MOBILE_PLUGIN_DOWNLOAD: release metadata %w",e)}
    return parseRelease(data)
}

func parseRelease(data []byte)(asset,error){
    return parseTarget(data,metadata.Version)
}

func parseTarget(data []byte,target string)(asset,error){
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
        if !download.MatchingTarget(release.Tag,v,target){return asset{},invalid}
        digest,ok:=strings.CutPrefix(a.Digest,"sha256:")
        if a.Size<=0||a.Size>maxArchive{return asset{},invalid}
        if !ok||len(digest)!=64{return asset{},invalid}
        if selected.Version!=""{return asset{},invalid}
        selected=asset{v,metadata.Repository+"/releases/download/"+release.Tag+"/"+a.Name,digest,a.Size}
    }
    if selected.Version!=""{return selected,nil}
    return asset{},errors.New("no official mobile-devices plugin for this host in the matching Core release")
}

func (m *Manager)mobileUpgrade()upgrade.Plugin{
    return upgrade.Plugin{Name:"mobile-devices",Installed:func()(string,error){
        s,err:=m.read()
        if errors.Is(err,missing){return "",nil}
        return s.Current.Version,err
    },Preflight:func(ctx context.Context,next string,data []byte,online bool)error{
        dir,e:=os.MkdirTemp("","janus-mobile-check-");if e!=nil{return e}
        defer os.RemoveAll(dir)
        if e=unpack(dir,data,&version{});e!=nil{return e}
        self,e:=os.Executable();if e!=nil{return e}
        if e=checkMobileTicket(self,filepath.Join(dir,mobileapi.Executable),online);e!=nil{return errors.New("mobile signature or notarization unavailable; verify the download on this Mac while online")}
        return ctx.Err()
    },Activate:func(cmd *cobra.Command,next string,data []byte)error{
        a:=asset{Version:next,Digest:fmt.Sprintf("%x",sha256.Sum256(data)),Size:len(data)}
        local:=*m
        local.verify=func(path string)error{
            self,e:=os.Executable();if e!=nil{return e}
            return checkMobileTicket(self,path,false)
        }
        return local.activate(cmd,a,data,true)
    },Rollback:func(cmd *cobra.Command)error{
        return m.manage(cmd,"rollback")
    }}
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
        fmt.Fprintf(cmd.ErrOrStderr(),"Install mobile-devices %s on this Mac (%s, %.2f MiB)? [y/N] ",a.Version,runtime.GOARCH,float64(a.Size)/(1<<20))
        answer,e:=bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
        if e!=nil||!strings.EqualFold(strings.TrimSpace(answer),"y")&&!strings.EqualFold(strings.TrimSpace(answer),"yes"){return missing}
    }
    data,e:=download.Archive(cmd.Context(),a.archive(),cmd.ErrOrStderr())
    if e!=nil{return fmt.Errorf("MOBILE_PLUGIN_DOWNLOAD: plugin archive %w",e)}
    if f,ok:=cmd.ErrOrStderr().(*os.File);ok&&term.IsTerminal(int(f.Fd())){fmt.Fprintln(f,"==> Verifying signature and notarization")}
    if e=m.activate(cmd,a,data,upgrade);e!=nil{return e}
    fmt.Fprintln(cmd.ErrOrStderr(),"Installed mobile-devices",a.Version)
    return nil
}

func (m *Manager)manage(cmd *cobra.Command,action string)error{
    if !supported(){return unsupported}
    if action=="install"||action=="upgrade"{return m.install(cmd,action=="upgrade",false)}
    if action=="list"||action=="info"{
        s,e:=m.read()
        if errors.Is(e,missing){fmt.Fprintf(cmd.OutOrStdout(),"mobile-devices  not installed  darwin/%s  janus plugin install mobile-devices\n",runtime.GOARCH);return nil}
        if e!=nil{return e}
        v:=s.Current
        compatible:=v.Protocol==mobileapi.Protocol&&v.Arch==runtime.GOARCH
        fmt.Fprintf(cmd.OutOrStdout(),"mobile-devices  %s  darwin/%s  protocol %d  compatible=%t\n",v.Version,v.Arch,v.Protocol,compatible)
        return nil
    }
    unlock,e:=m.lock();if e!=nil{return e};defer unlock()
    if action=="remove"{
        e=os.Remove(filepath.Join(m.dir,"current.json"));if e!=nil&&!os.IsNotExist(e){return e}
        m.prune(state{})
        fmt.Fprintln(cmd.OutOrStdout(),"mobile-devices plugin removed. Device history and SQLite registrations retained.")
        return nil
    }
    s,e:=m.read();if e!=nil{return e}
    if s.Previous.Directory==""{return errors.New("no previous mobile-devices version available")}
    f,e:=m.verified(s.Previous);if e!=nil{return e};defer f.Close()
    if e=handshake(cmd,f,s.Previous);e!=nil{return e}
    return m.write(state{Current:s.Previous,Previous:s.Current})
}
