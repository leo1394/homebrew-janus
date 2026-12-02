package cli

import (
    "encoding/json"
    "bytes"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "time"
    "text/tabwriter"

    "github.com/spf13/cobra"
    browserextension "github.com/leo1394/homebrew-janus/browser-extension"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/website"
)

type browserConfig struct { ExtensionID string `json:"extensionId"`; Browser string `json:"browser"` }
func browserCommand(s store.Store,namespace string)*cobra.Command{
    root:=&cobra.Command{Use:"browser",Short:"Connect the browser extension to native website approval."}
    root.AddCommand(&cobra.Command{Use:"list",Short:"List Chrome and Edge native host registrations (read-only).",Long:"Show each browser's registered extension ID and native messaging registration files. This does not inspect whether the extension is installed or enabled in the browser. Missing or inconsistent records are reported without creating, repairing or deleting registration.",Args:cobra.NoArgs,Example:"  janus browser list\n  janus browser uninstall chrome",RunE:func(cmd *cobra.Command,args []string)error{
        home,err:=os.UserHomeDir();if err!=nil{return err}
        out:=tabwriter.NewWriter(cmd.OutOrStdout(),0,4,2,' ',0)
        fmt.Fprintln(out,"BROWSER\tEXTENSION ID\tNATIVE HOST REGISTRATION")
        for _,b:=range []struct{key,name,product string}{{"chrome","Chrome","Google/Chrome"},{"edge","Edge","Microsoft Edge"}}{
            id,status:=browserRegistrationStatus(s.Root,home,b.key,b.product)
            fmt.Fprintf(out,"%s\t%s\t%s\n",b.name,id,status)
        }
        if err:=out.Flush();err!=nil{return err}
        fmt.Fprintln(cmd.OutOrStdout(),"Registration records only; extension installation/enabled state and host connectivity are not checked.");return nil
    }})
    root.AddCommand(&cobra.Command{Use:"export DIRECTORY",Short:"Export the bundled extension to a new directory for Chrome or Edge.",Args:cobra.ExactArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        if err:=os.Mkdir(args[0],0700);err!=nil{return fmt.Errorf("extension directory must be new: %w",err)}
        entries,err:=browserextension.Files.ReadDir(".");if err!=nil{return err}
        for _,entry:=range entries{data,err:=browserextension.Files.ReadFile(entry.Name());if err!=nil{return err};if err=os.WriteFile(filepath.Join(args[0],entry.Name()),data,0600);err!=nil{return err}}
        fmt.Fprintln(cmd.OutOrStdout(),"Extension exported. Load this directory as an unpacked extension, then register its ID with janus browser install.");return nil
    }})
    var browser,id string;var installIdle time.Duration
    install:=&cobra.Command{Use:"install",Short:"Register a Chrome or Edge Native Messaging host for an explicit extension ID.",Args:cobra.NoArgs,RunE:func(cmd *cobra.Command,args []string)error{
        if installIdle<5*time.Minute||installIdle>time.Hour{return errors.New("idle timeout must be 5m to 1h")}
        if browser!="chrome"&&browser!="edge"{return errors.New("browser must be chrome or edge")}
        if err:=website.CheckExtensionOrigin("chrome-extension://"+id+"/",id);err!=nil{return err}
        executable,err:=os.Executable();if err!=nil{return err}
        // Homebrew upgrades must retain a stable prefix/bin launcher target.
        if index:=strings.Index(executable,"/Cellar/janus/");index>=0{executable=filepath.Join(executable[:index],"bin","janus")}
        home,err:=os.UserHomeDir();if err!=nil{return err}
        dir:=filepath.Join(s.Root,"browser");if err:=store.SecureDir(dir);err!=nil{return err}
        config:=filepath.Join(dir,browser+".json");data,_:=json.Marshal(browserConfig{ExtensionID:id,Browser:browser})
        if err:=os.WriteFile(config,data,0600);err!=nil{return err}
        launcher:=filepath.Join(dir,browser+"-host")
        quote:=func(v string)string{return "'"+strings.ReplaceAll(v,"'","'\\''")+"'"}
        prefix:="#!/bin/sh\n"
        if namespace!=""{prefix+="export JANUS_DEV_DATA_DIR="+quote(s.Root)+"\n"}
        script:=prefix+"exec "+quote(executable)+" browser host --browser "+quote(browser)+" --idle-timeout "+quote(installIdle.String())+" \"$@\"\n"
        if err:=os.WriteFile(launcher,[]byte(script),0700);err!=nil{return err}
        product:="Google/Chrome";if browser=="edge"{product="Microsoft Edge"}
        manifests:=filepath.Join(home,"Library","Application Support",product,"NativeMessagingHosts")
        if err:=os.MkdirAll(manifests,0700);err!=nil{return err}
        manifest:=map[string]any{"name":"com.janus.ai.confidential.browser","description":"Janus website credential approval","path":launcher,"type":"stdio","allowed_origins":[]string{"chrome-extension://"+id+"/"}}
        data,_=json.MarshalIndent(manifest,"","  ")
        if err:=os.WriteFile(filepath.Join(manifests,"com.janus.ai.confidential.browser.json"),data,0600);err!=nil{return err}
        fmt.Fprintln(cmd.OutOrStdout(),"Browser host registered. Load the Janus extension and click it on the approved website.");return nil
    }}
    install.Flags().DurationVar(&installIdle,"idle-timeout",15*time.Minute,"Website authorization timeout (5m to 1h)")
    install.Flags().StringVar(&browser,"browser","chrome","chrome or edge")
    install.Flags().StringVar(&id,"extension-id","","Exact installed extension ID (required)")
    root.AddCommand(install)
    var hostBrowser string;var idle time.Duration
    host:=&cobra.Command{Use:"host EXTENSION_ORIGIN",Hidden:true,Args:cobra.ExactArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        if hostBrowser!="chrome"&&hostBrowser!="edge"{return errors.New("invalid browser")}
        data,err:=os.ReadFile(filepath.Join(s.Root,"browser",hostBrowser+".json"));if err!=nil{return errors.New("browser host is not registered")}
        var config browserConfig;if json.Unmarshal(data,&config)!=nil||config.Browser!=hostBrowser{return errors.New("invalid browser registration")}
        if err:=website.CheckExtensionOrigin(args[0],config.ExtensionID);err!=nil{return err}
        name:="Chrome";if hostBrowser=="edge"{name="Edge"}
        h:=&website.Host{Store:s,Namespace:namespace,Browser:name,Idle:idle,Confirm:database.ConfirmWebsite,Registered:func()bool{current,err:=os.ReadFile(filepath.Join(s.Root,"browser",hostBrowser+".json"));return err==nil&&bytes.Equal(current,data)}};if err:=h.Init();err!=nil{return err}
        closeControl,err:=h.Control(cmd.Context());if err!=nil{return err};defer closeControl()
        return h.Serve(cmd.Context(),cmd.InOrStdin(),cmd.OutOrStdout())
    }}
    host.Flags().StringVar(&hostBrowser,"browser","chrome","Registered browser")
    host.Flags().DurationVar(&idle,"idle-timeout",15*time.Minute,"Idle authorization timeout (5m to 1h)")
    root.AddCommand(host)
    root.AddCommand(&cobra.Command{Use:"uninstall chrome|edge",Short:"Remove only Janus browser registration, preserving accounts and credentials.",Args:cobra.ExactArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        product:="";switch args[0]{case "chrome":product="Google/Chrome";case "edge":product="Microsoft Edge";default:return errors.New("browser must be chrome or edge")}
        home,err:=os.UserHomeDir();if err!=nil{return err}
        paths:=[]string{filepath.Join(home,"Library","Application Support",product,"NativeMessagingHosts","com.janus.ai.confidential.browser.json"),filepath.Join(s.Root,"browser",args[0]+".json"),filepath.Join(s.Root,"browser",args[0]+"-host")}
        for _,path:=range paths{if err:=os.Remove(path);err!=nil&&!os.IsNotExist(err){return err}};fmt.Fprintln(cmd.OutOrStdout(),"Browser registration removed; accounts and credentials preserved.");return nil
    }})
    return root
}

// Inspect registration metadata only; do not execute the launcher or contact a browser.
func browserRegistrationStatus(root,home,browser,product string)(string,string){
    read:=func(path string)([]byte,error){
        info,err:=os.Lstat(path);if err!=nil{return nil,err}
        if !info.Mode().IsRegular()||info.Size()>65536{return nil,errors.New("invalid registration file")}
        return os.ReadFile(path)
    }
    configData,configErr:=read(filepath.Join(root,"browser",browser+".json"))
    manifestData,manifestErr:=read(filepath.Join(home,"Library","Application Support",product,"NativeMessagingHosts","com.janus.ai.confidential.browser.json"))
    id:="—";var config browserConfig
    validConfig:=configErr==nil&&json.Unmarshal(configData,&config)==nil&&config.Browser==browser&&website.CheckExtensionOrigin("chrome-extension://"+config.ExtensionID+"/",config.ExtensionID)==nil
    if validConfig{id=config.ExtensionID}
    launcher:=filepath.Join(root,"browser",browser+"-host")
    info,launcherErr:=os.Lstat(launcher)
    if os.IsNotExist(configErr)&&os.IsNotExist(manifestErr)&&os.IsNotExist(launcherErr){return id,"not registered"}
    if configErr!=nil&&!os.IsNotExist(configErr)||manifestErr!=nil&&!os.IsNotExist(manifestErr)||launcherErr!=nil&&!os.IsNotExist(launcherErr){return id,"unreadable or invalid registration"}
    if os.IsNotExist(configErr){return id,"incomplete: extension registration missing"}
    if !validConfig{return id,"invalid extension registration"}
    if os.IsNotExist(manifestErr){return id,"incomplete: native manifest missing"}
    var manifest struct{Name,Path,Type string;AllowedOrigins []string `json:"allowed_origins"`}
    if json.Unmarshal(manifestData,&manifest)!=nil{return id,"invalid native manifest"}
    if manifest.Name!="com.janus.ai.confidential.browser"||manifest.Type!="stdio"||manifest.Path!=launcher||len(manifest.AllowedOrigins)!=1||manifest.AllowedOrigins[0]!="chrome-extension://"+id+"/"{return id,"mismatched native manifest"}
    if os.IsNotExist(launcherErr){return id,"incomplete: launcher missing"}
    if !info.Mode().IsRegular()||info.Mode().Perm()&0100==0{return id,"invalid launcher"}
    return id,"registered (files consistent)"
}
