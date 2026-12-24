package cli

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "sort"
    "path/filepath"
    "strings"
    "text/tabwriter"

    "github.com/spf13/cobra"
    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/database"
    "github.com/leo1394/homebrew-janus/internal/cliprovider"
    "github.com/leo1394/homebrew-janus/internal/selector"
    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/pkg/janus"
)

func credentialCommand(s store.Store,r janus.SSHRuntime,db database.Runtime)*cobra.Command{
    var rotate,edit,remove,asJSON,connect bool
    var add,iamHost,iamNamespace,environment,username,websiteURL,websiteDomain,accountName,browser string
    command:=&cobra.Command{Use:"credential [--rotate|--edit|--remove|--connect] [ID|NAME]",Short:"Manage credentials by account or device ID/name.",Long:"List saved accounts and manage credentials. Omit ID|NAME with an operation to select an eligible account or device interactively.\n\n--rotate (also available as janus rotate) accepts an account or device ID/name. SSH and Agent devices rotate their SSH credentials; PostgreSQL and MySQL devices resolve to their linked account. SSH, PostgreSQL, MySQL and CLI replacement credentials are verified before selection; the old Keychain item is retained. Website passwords are staged until the user confirms login in the extension.\n--edit accepts only a PostgreSQL, MySQL, website or CLI provider account ID/name; website replacements require explicit user confirmation after testing.\n--remove deletes an unreferenced account and its selected Keychain credential (plus any staged website candidate). Previous credential items remain preserved. Use janus remove ID|NAME to remove an account or device.",Example:"  janus credential --add website --domain example.com --username alice\n  janus credential --connect ACCOUNT_ID\n  janus credential --rotate\n  janus credential --edit\n  janus credential --remove\n  janus credential --rotate macOS-Runner\n  janus credential --rotate ACCOUNT_ID\n  janus credential --edit ACCOUNT_ID\n  janus remove ACCOUNT_OR_DEVICE_ID",Args:cobra.MaximumNArgs(1),RunE:func(cmd *cobra.Command,args []string)error{
        if add!=store.IAMProvider&&(cmd.Flags().Changed("iam-host")||cmd.Flags().Changed("iam-namespace")){return errors.New("IAM options require --add iam")}
        if add=="website"{
            if cmd.Flags().Changed("input")&&credentialinput.Mode(cmd.Context())==credentialinput.TTY{return errors.New("website passwords require the native dialog")}
            if len(args)!=0{return errors.New("website add does not accept an existing account")}
            if cmd.Flags().Changed("domain")&&cmd.Flags().Changed("url"){return errors.New("use either --domain or --url, not both")}
            if cmd.Flags().Changed("domain"){origin,err:=store.WebsiteDomain(websiteDomain);if err!=nil{return err};websiteURL=origin}
            a,err:=s.PrepareWebsiteAccount(websiteURL,username,accountName);if err!=nil{return err}
            secret,err:=database.WebsitePassword(cmd.Context(),a,db.Namespace,"",true);for i:=range secret{secret[i]=0};if err!=nil{return err}
            if err:=s.RegisterWebsiteAccount(a);err!=nil{return err}
            if asJSON{return json.NewEncoder(cmd.OutOrStdout()).Encode(a)}
            fmt.Fprintf(cmd.OutOrStdout(),"Website account saved (unverified): %s\nUse the browser extension on %s to fill and confirm login.\n",a.ID,a.WebsiteOrigin);return nil
        }
        if connect{
            if len(args)==0{
                accounts,err:=s.Accounts();if err!=nil{return err};rows:=[]selector.Candidate{}
                for _,a:=range accounts{if a.Provider=="website"{rows=append(rows,selector.Candidate{Name:a.Name,Path:a.ID,Detail:a.WebsiteOrigin})}}
                if len(rows)==0{return errors.New("no website accounts saved")}
                selected,ok,err:=selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:"Select website account"},rows);if err!=nil{return err};if !ok{return errors.New("account selection canceled")};args=[]string{selected.Path}
            }
            a,err:=s.Account(args[0]);if err!=nil{return err};if a.Provider!="website"{return errors.New("--connect currently requires a website account")}
            app:="Google Chrome";if browser=="edge"{app="Microsoft Edge"}else if browser!="chrome"{return errors.New("browser must be chrome or edge")}
            if err:=exec.CommandContext(cmd.Context(),"/usr/bin/open","-a",app,a.LoginURL).Run();err!=nil{return errors.New("cannot open website in selected browser")}
            fmt.Fprintln(cmd.OutOrStdout(),"Website opened. Click the Janus extension and select the account to request native approval; login is not yet verified.");return nil
        }
        if add!=""{
            if add!=store.IAMProvider||len(args)!=0||iamHost==""||environment==""||username==""||cmd.Flags().Changed("domain")||cmd.Flags().Changed("url"){return errors.New("use credential --add iam --iam-host HOST --environment ENV --username USER")}
            account,err:=s.PrepareCLIAccount(username,environment,iamHost,iamNamespace);if err!=nil{return err}
            client:=cliprovider.New(account);defer client.Close()
            if err:=database.Enroll(cmd.Context(),account,db.Namespace,janus.Profile{},func(secret []byte)error{return client.Login(cmd.Context(),secret)});err!=nil{return err}
            if err:=s.RegisterCLIAccount(account);err!=nil{return err};return json.NewEncoder(cmd.OutOrStdout()).Encode(cliprovider.Metadata(account))
        }
        if !rotate&&!edit&&!remove{
            if len(args)>0{return errors.New("specify --rotate, --edit or --remove")}
            rows,err:=s.Accounts();if err!=nil{return err};if asJSON{return json.NewEncoder(cmd.OutOrStdout()).Encode(rows)}
            if len(rows)==0{fmt.Fprintln(cmd.OutOrStdout(),"No accounts saved. Use janus spawn pg USER@HOST or janus spawn mysql USER@HOST");return nil}
            w:=tabwriter.NewWriter(cmd.OutOrStdout(),0,4,2,' ',0)
            fmt.Fprintln(w,"ID\tNAME\tPROVIDER\tUSER\tHOST\tPORT")
            for _,a:=range rows{fmt.Fprintf(w,"%s\t%s\t%s\t%s\t%s\t%d\n",a.ID,a.Name,a.Provider,a.User,a.Host,a.Port)};return w.Flush()
        }
        if len(args)==0{
            operation:="rotate";if edit{operation="edit"};if remove{operation="remove"}
            rows,err:=s.List();if err!=nil{return err};accounts,err:=s.Accounts();if err!=nil{return err}
            title:="Select account to "+operation;if rotate{title="Select device or account whose credentials to rotate"}
            target,err:=chooseCredentialTarget(rows,accounts,operation,func(candidates []selector.Candidate)(selector.Candidate,bool,error){
                return selector.SelectOne(cmd.Context(),os.Stdin,cmd.ErrOrStderr(),selector.Prompt{Title:title,EmptySelectionNotice:"Select one target before confirming."},candidates)
            });if err!=nil{return err};args=[]string{target}
        }
        var selectedDevice string
        a,err:=s.Account(args[0])
        if err!=nil{
            if edit{return fmt.Errorf("--edit requires an account ID or name, not a device; run janus credential to list accounts: %w",err)}
            target:=args[0]
            if rotate{alias,e:=s.DatabaseAlias(target);if e!=nil{return e};if alias!=""{target=alias}}
            rows,listErr:=s.List();if listErr!=nil{return listErr};p,resolveErr:=resolve(rows,target);if resolveErr!=nil{return err}
            if p.IsNetworkDatabase(){selectedDevice=p.ID;a,err=s.Account(p.AccountID);if err!=nil{return err}}else{
                if !rotate{return errors.New("SSH devices support --rotate; use remove for SSH device removal")}
                if manager,ok:=r.(managedSSH);ok&&p.DeviceType()=="ssh"{
                    if err:=manager.ManageSSH(cmd.Context(),p,"rotate","");err!=nil{return err}
                    fmt.Fprintln(cmd.OutOrStdout(),"SSH credential verified and updated.");return nil
                }
                recovery,ok:=r.(interface{RecoverCredential(context.Context,janus.Profile)error});if !ok{return errors.New("runtime does not support credential rotation")}
                if err:=recovery.RecoverCredential(cmd.Context(),p);err!=nil{return err}
                fmt.Fprintln(cmd.OutOrStdout(),"Credential verified and selected. Previous Keychain item and active sessions are preserved.");return nil
            }
        }
        if remove{return s.RemoveAccount(a.ID,func(account store.Account)error{return database.DeleteCredential(cmd.Context(),account,db.Namespace)})}
        // Editing authentication material is a verified replacement, not an
        // in-place overwrite. Endpoint/user edits require a new target/account.
        var token [16]byte;if _,err:=rand.Read(token[:]);err!=nil{return err}
        replacement:=a;replacement.CredentialID="account:"+hex.EncodeToString(token[:]);replacement.Revision++
        if a.Provider=="website"{
            if cmd.Flags().Changed("input")&&credentialinput.Mode(cmd.Context())==credentialinput.TTY{return errors.New("website passwords require the native dialog")}
            replacement.CredentialID=a.CredentialID;replacement.CandidateCredentialID="account:"+hex.EncodeToString(token[:])
            staged:=replacement;staged.CredentialID=replacement.CandidateCredentialID
            secret,err:=database.WebsitePassword(cmd.Context(),staged,db.Namespace,"",true);for i:=range secret{secret[i]=0};if err!=nil{return err}
            if err:=s.ReplaceAccount(a,replacement);err!=nil{return err}
            fmt.Fprintln(cmd.OutOrStdout(),"Candidate saved. Original credential remains selected. Test the candidate in the browser extension, then explicitly confirm successful login.");return nil
        }
        if a.Provider==store.IAMProvider{
            replacement.IAMNeedsRotation=false
            client:=cliprovider.New(replacement);defer client.Close()
            if err:=database.Enroll(cmd.Context(),replacement,db.Namespace,janus.Profile{},func(secret []byte)error{return client.Login(cmd.Context(),secret)});err!=nil{return err}
            if err:=s.ReplaceAccount(a,replacement);err!=nil{return err};fmt.Fprintln(cmd.OutOrStdout(),"CLI provider credential verified and replaced; old item retained.");return nil
        }
        rows,err:=s.List();if err!=nil{return err}
        target,saved:=mysqlCredentialTarget(rows,a,selectedDevice)
        if a.Provider=="postgresql"&&saved.ID==""{return errors.New("select a saved PostgreSQL device to verify the replacement credential")}
        if saved.IsPostgreSQL(){
            active,err:=db.ActivePostgres(cmd.Context(),saved);if err!=nil{return err}
            if len(active)==1{saved.Database=active[0]}
        }
        err=database.Enroll(cmd.Context(),replacement,db.Namespace,saved,func(secret []byte)error{
            var failure error
            if saved.IsPostgreSQL(){failure=database.VerifyCredential(cmd.Context(),saved,secret)}else{
                connection,openErr:=database.Open(cmd.Context(),target,secret);failure=openErr;if failure==nil{connection.Close()}
            }
            if failure!=nil{return errors.New("replacement credential verification failed; original selection retained")}
            return nil
        },target.ApprovalMode())
        if err!=nil{return err}
        if err:=s.ReplaceAccount(a,replacement);err!=nil{return err}
        fmt.Fprintln(cmd.OutOrStdout(),"Credential verified and replaced. Old Keychain item retained; previous database sessions are revoked.");return nil
    }}
    command.Flags().BoolVar(&connect,"connect",false,"Open the saved website login URL; approve filling in the extension")
    command.Flags().StringVar(&websiteDomain,"domain","","Exact website domain (optional :port); no subdomain sharing")
    command.Flags().StringVar(&websiteURL,"url","","HTTP(S) login URL; preserve path, discard query/fragment; match accounts by exact origin")
    command.Flags().StringVar(&accountName,"name","","Website account display name")
    command.Flags().StringVar(&browser,"browser","chrome","Browser for --connect: chrome or edge")
    command.Flags().StringVar(&add,"add","","Add an IAM or website account (website passwords require the native dialog)")
    command.Flags().StringVar(&iamHost,"iam-host","","IAM hostname for enrollment (HTTPS on port 443)")
    command.Flags().StringVar(&iamNamespace,"iam-namespace","iam","IAM protocol header namespace (X-<namespace>-Environment)")
    command.Flags().StringVar(&environment,"environment","","IAM environment, e.g. test or prod")
    command.Flags().StringVar(&username,"username","","Account username")
    command.Flags().BoolVar(&rotate,"rotate",false,"Rotate credentials by account or device ID/name; preserve the previous entry")
    command.Flags().BoolVar(&edit,"edit",false,"Replace an account password; website candidates require explicit browser login confirmation")
    command.Flags().BoolVar(&remove,"remove",false,"Delete an unreferenced account and its selected Keychain credential")
    command.Flags().BoolVar(&asJSON,"json",false,"List public account metadata as JSON")
    command.MarkFlagsMutuallyExclusive("add","rotate","edit","remove","connect")
    command.MarkFlagsMutuallyExclusive("rotate","edit","remove","connect","json")
    command.ValidArgsFunction=func(cmd *cobra.Command,args []string,toComplete string)([]string,cobra.ShellCompDirective){out:=[]string{};if len(args)>0{return out,cobra.ShellCompDirectiveNoFileComp};accounts,_:=s.Accounts();for _,a:=range accounts{if strings.HasPrefix(a.Name,toComplete){out=append(out,a.Name)}};if edit{return out,cobra.ShellCompDirectiveNoFileComp};rows,_:=s.List();for _,p:=range rows{if strings.HasPrefix(p.Name,toComplete){out=append(out,p.Name)}};return out,cobra.ShellCompDirectiveNoFileComp}
    return command
}
func mysqlCredentialTarget(rows []janus.Profile,a store.Account,selected string)(database.Target,janus.Profile){
    target:=database.Target{Provider:a.Provider,Host:a.Host,Port:a.Port,User:a.User}
    var saved janus.Profile
    for _,p:=range rows{
        if !p.IsNetworkDatabase()||p.Type!=a.Provider||p.AccountID!=a.ID||selected!=""&&p.ID!=selected{continue}
        // Account-only rotation may cover multiple devices. Keep the original
        // verification target, but do not present one name for the whole account.
        if saved.ID!=""{return target,janus.Profile{}}
        target=database.ProfileTarget(p);saved=p
    }
    return target,saved
}
// Keep picker eligibility specific to the operation; store methods recheck
// references and account revisions when performing the mutation.
func chooseCredentialTarget(rows []janus.Profile,accounts []store.Account,operation string,pick func([]selector.Candidate)(selector.Candidate,bool,error))(string,error){
    if operation!="rotate"&&operation!="edit"&&operation!="remove"{return "",errors.New("unknown credential operation")}
    candidates:=[]selector.Candidate{};targets:=map[string]string{};referenced:=map[string]bool{};supported:=map[string]bool{}
    for _,a:=range accounts{supported[a.ID]=a.Provider=="mysql"||a.Provider=="postgresql"||a.Provider==store.IAMProvider||a.Provider=="website"}
    rows=append([]janus.Profile(nil),rows...)
    sort.SliceStable(rows,func(i,j int)bool{return janus.PlatformOrder(rows[i].DevicePlatform())<janus.PlatformOrder(rows[j].DevicePlatform())})
    for _,p:=range rows{
        if p.AccountID!=""{referenced[p.AccountID]=true}
        eligible:=p.IsNetworkDatabase()&&supported[p.AccountID] || operation=="rotate"&&(p.IsAgent()||p.DevicePlatform()=="terminal"&&p.DeviceType()=="ssh")
        if operation!="rotate"||!eligible{continue}
        id:=displayID(p.ID);targets[id]=p.ID;candidates=append(candidates,selector.Candidate{Name:p.Name,Path:id,Detail:p.DeviceType()+" · "+store.Target(p)})
    }
    for _,a:=range accounts{
        if !supported[a.ID]||operation=="remove"&&referenced[a.ID]{continue}
        detail:=fmt.Sprintf("%s account · %s@%s:%d",a.Provider,a.User,a.Host,a.Port);if a.Environment!=""{detail+=" · "+a.Environment}
        targets[a.ID]=a.ID;candidates=append(candidates,selector.Candidate{Name:a.Name,Path:a.ID,Detail:detail})
    }
    kind:="accounts";if operation=="rotate"{kind="accounts or devices"}
    if len(candidates)==0{return "",fmt.Errorf("no eligible %s for --%s",kind,operation)}
    selected,ok,err:=pick(candidates);if err!=nil{return "",fmt.Errorf("credential selector: %w; specify an ID or name from eligible %s when non-interactive",err,kind)}
    if !ok{return "",errors.New("credential selection cancelled")}
    target,ok:=targets[selected.Path];if !ok{return "",errors.New("selected credential target no longer exists")};return target,nil
}
func databaseSessionCommand(cmd *cobra.Command,r database.Runtime,method,id string)error{
    paths,err:=filepath.Glob(filepath.Join(r.Store.Root,"mysql","*.sock"));pgPaths,_:=filepath.Glob(filepath.Join(r.Store.Root,"postgresql","*.sock"));paths=append(paths,pgPaths...);cliPaths,_:=filepath.Glob(filepath.Join(r.Store.Root,"cli","*.sock"));paths=append(paths,cliPaths...);websitePaths,_:=filepath.Glob(filepath.Join(r.Store.Root,"website","*.sock"));paths=append(paths,websitePaths...);if err!=nil{return err};all:=[]database.SessionInfo{}
    for _,path:=range paths{c,err:=database.Dial(cmd.Context(),path);if err!=nil{continue};reply,err:=c.Call(cmd.Context(),database.Request{Method:"list"});if err!=nil{c.Close();return err}
        if method=="list"{all=append(all,reply.Sessions...);c.Close();continue}
        for _,s:=range reply.Sessions{if s.ID==id{_,err:=c.Call(cmd.Context(),database.Request{Method:method,SessionID:id});c.Close();return err}};c.Close()
    }
    if method!="list"{return errors.New("unknown managed session")};return json.NewEncoder(cmd.OutOrStdout()).Encode(all)
}

// Reuse the credential rotation handler and its target eligibility, verification
// and preservation rules; rotate exposes no second credential implementation.
func rotateCommand(s store.Store,r janus.SSHRuntime,db database.Runtime)*cobra.Command{
    recovery:=credentialCommand(s,r,db)
    _ = recovery.Flags().Set("rotate","true")
    return &cobra.Command{Use:"rotate [ID|NAME]",Short:"Rotate credentials by device or account.",Long:"Rotate credentials by device or account ID/name. Equivalent to janus credential --rotate ID|NAME. Omit the target to select an eligible device or account.\n\nReplacement credentials follow the same verification and preservation rules as --rotate. Previous Keychain entries are retained; website candidates require explicit successful-login confirmation in the browser extension.",Example:"  janus rotate\n  janus rotate DEVICE_ID\n  janus rotate ACCOUNT_ID",Args:cobra.MaximumNArgs(1),ValidArgsFunction:recovery.ValidArgsFunction,RunE:recovery.RunE}
}
