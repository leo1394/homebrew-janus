package cli

import (
    "context"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "regexp"
    "strings"
    "unicode"

    "github.com/leo1394/homebrew-janus/internal/credentialinput"
    "github.com/leo1394/homebrew-janus/internal/approvalplugin"
    "github.com/leo1394/homebrew-janus/internal/terminal"
    "github.com/spf13/cobra"
)

type commandFailure struct{path string;cause error}
func(e *commandFailure)Error()string{return e.cause.Error()}
func(e *commandFailure)Unwrap()error{return e.cause}
func commandError(path string,err error)error{if err==nil{return nil};return &commandFailure{path,err}}
type failureDiagnostic struct{title,stage string;details,actions []string;canceled bool}

// ReportError is the human CLI boundary. Protocol payloads and already-rendered
// reports keep their original contracts; classification never retries an action.
func ReportError(cmd *cobra.Command,err error){
    if err==nil||ErrorAlreadyReported(err){return}
    out:=io.Writer(os.Stderr);path:="janus"
    if cmd!=nil{out=cmd.ErrOrStderr();path=cmd.CommandPath()}
    var contextual *commandFailure;if errors.As(err,&contextual){path=contextual.path}
    if renderUnknownCommand(out,cmd,err){return}
    diagnostic:=diagnoseFailure(path,err)
    if diagnostic.canceled{renderFailure(out,diagnostic);return}
    if machineErrors(cmd){fmt.Fprintln(out,"Error:",err);fmt.Fprintln(out,"Run 'janus help' for usage.");return}
    renderFailure(out,diagnostic)
}
func machineErrors(cmd *cobra.Command)bool{
    if cmd==nil{return false};if cmd.Hidden{return true};if cmd.HasSubCommands(){return false}
    if flag:=cmd.Flags().Lookup("json");flag!=nil&&flag.Value.String()=="true"{return true}
    path:=cmd.CommandPath()
    for _,prefix:=range []string{"janus bridge","janus session serve","janus browser host","janus agent a2x","janus agent acp","janus agent service","janus agent grant","janus agent tasks","janus agent delegated","janus session list","janus session close","janus session revoke"}{if path==prefix||strings.HasPrefix(path,prefix+" "){return true}}
    if strings.HasPrefix(path,"janus agent "){switch cmd.Name(){case "info","status","send","grant","revoke","call":return true}}
    return false
}
var diagnosticEscape=regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)
func diagnosticText(v string)string{
    // Do not let remote diagnostics inject terminal controls or visual direction.
    v=diagnosticEscape.ReplaceAllString(v,"")
    return strings.Map(func(r rune)rune{if r=='\n'||r=='\t'{return r};if unicode.IsControl(r)||unicode.In(r,unicode.Cf){return -1};return r},v)
}
func renderFailure(out io.Writer,d failureDiagnostic){
    style:=terminal.New(out)
    fmt.Fprintln(out,style.Failure(d.title))
    if d.canceled{return}
    if d.stage==""{fmt.Fprintf(out,"\n  %s Failure point: not determined from this diagnostic\n",style.Pending("—"))}else{fmt.Fprintf(out,"\n  %s Failed at: %s\n",style.Failure("✘"),d.stage)}
    if len(d.details)>0{fmt.Fprintln(out,"\nDetails:");for _,detail:=range d.details{for _,line:=range strings.Split(diagnosticText(detail),"\n"){if strings.TrimSpace(line)!=""{fmt.Fprintln(out,"  "+line)}}}}
    if len(d.actions)>0{fmt.Fprintln(out,"\n"+style.Warning("Next steps:"));for _,action:=range d.actions{if strings.HasPrefix(action,"janus "){fmt.Fprintln(out,"  "+style.Identifier(action))}else{fmt.Fprintln(out,"  "+action)}}}
}
func diagnoseFailure(path string,err error)failureDiagnostic{
    text:=diagnosticText(err.Error());lower:=strings.ToLower(text)
    help:=path+" --help"
    d:=failureDiagnostic{title:"Command failed: "+path+".",details:[]string{text}}
    set:=func(title,stage string,actions ...string)failureDiagnostic{d.title=title;d.stage=stage;d.actions=actions;return d}
    if errors.Is(err,errApprovalOwner){
        actions:=[]string{"Complete the system prompt on the Mac desktop as the account running Janus."}
        if path=="janus approval set"||path=="janus approval policy"{
            actions=append(actions,"Over SSH, use a private foreground terminal and the current Mac account's login password. Do not pass passwords as arguments.","janus approval set --input tty")
        }
        return set("Approval settings unchanged.","macOS owner verification",actions...)
    }
    if errors.Is(err,errApprovalStorage){
        return set("Could not confirm approval settings.","macOS approval policy storage","Check the signed CLI and helper versions and unlock the login Keychain. Inspect each device with janus approval show ID before retrying.")
    }
    if errors.Is(err,approvalplugin.Missing)&&strings.HasPrefix(path,"janus approval"){
        return set("Remote approval is not installed.","Remote approval service","Install the phone approval plugin, configure a notification address and pair a phone before changing the policy.","janus plugin install remote-approval","janus approval transport show")
    }
    if errors.Is(err,approvalplugin.ErrPairing)||errors.Is(err,errApprovalQuorum){
        return set("Approval settings unchanged.","Phone pairing","Verify the configured address and pair the required phones.","janus approval transport show","janus approval pair","janus approval approvers")
    }
    if strings.Contains(text,"[PASSWORD_MISMATCH]"){
        return set("The two passwords did not match.","Credential input","Retry and enter the same device or account password at both prompts.")
    }
    if strings.Contains(text,"[INPUT_TIMEOUT]"){
        return set("Terminal input timed out.","Credential input","Retry when ready and complete both password prompts within 180 seconds.")
    }
    if strings.Contains(text,"[INPUT_CANCELLED]"){
        return set("Terminal input cancelled.","Credential input","Retry when ready to enter the password.")
    }
    if strings.Contains(text,"[INVALID_INPUT]"){
        return set("Invalid terminal input.","Credential input","Avoid control characters and enter at most 16384 bytes.")
    }
    if errors.Is(err,credentialinput.ErrUnavailable)||strings.Contains(text,"[INPUT_UNAVAILABLE]")||strings.Contains(text,"[TERMINAL_INPUT]"){
        return set("Password entry did not complete.","Credential input","Use a private foreground terminal with --input tty, or choose --input gui on a desktop.","Enter the password twice at the prompts. Keep it out of commands and chat.")
    }
    if strings.Contains(text,"[KEYCHAIN_LOCKED]"){
        return set("The login Keychain is locked.","Credential storage","Unlock the login Keychain on the Mac, or retry enrollment in a private interactive terminal with --input tty.")
    }
    if strings.Contains(text,"[KEYCHAIN_UNLOCK_CANCELLED]"){
        return set("Login Keychain unlock cancelled.","Credential storage","Retry when ready to unlock the macOS login Keychain.")
    }
    if strings.Contains(text,"[KEYCHAIN_UNLOCK_TIMEOUT]"){
        return set("Login Keychain unlock timed out.","Credential storage","Retry and complete the Keychain prompt within 60 seconds.")
    }
    if strings.Contains(text,"[KEYCHAIN_INTERACTION_REQUIRED]"){
        return set("macOS requires interaction to unlock the login Keychain.","Credential storage","Unlock the login Keychain in the Mac account running Janus, then retry the original command.")
    }
    if strings.Contains(text,"[KEYCHAIN_AUTH_DENIED]"){
        return set("macOS denied login Keychain authentication.","Credential storage","Verify the login Keychain password for the Mac account running Janus. Enter it only at the Keychain prompt.")
    }
    if strings.Contains(text,"[KEYCHAIN_UNLOCK_FAILED]"){
        return set("Could not unlock the macOS login Keychain.","Credential storage","Check the macOS status if provided. Unlock the login Keychain on the Mac before retrying.")
    }
    if errors.Is(err,errApprovalAddress)||errors.Is(err,errApprovalService){
        return set("Approval policy unchanged.","Remote approval notification address",
            "Check the running service with janus approval transport show.",
            "Configure one of the following with your certificate hostname and port or registered relay origin:",
            "sudo janus approval transport set private --private-endpoint https://host.example:28443",
            "sudo janus approval transport set relay --relay-origin https://relay.example",
            "After an address change, pair the phone again before enabling remote approval.")
    }
    if path=="janus upgrade"{
        switch{
        case strings.Contains(lower,"offline verification failed"),strings.Contains(lower,"invalid release signature"),strings.Contains(lower,"offline component"),strings.Contains(lower,"predates signed offline packages"):
            return set("Janus could not verify the update.","Signed release verification","Use a signed package for the same platform, installation method and installed plugins. Do not bypass verification.","janus upgrade --diagnose")
        case strings.Contains(lower,"administrator authorization or offline installation failed"):
            return set("The privileged update did not complete.","Ubuntu installation","Check the preceding system diagnostic and installed versions. Verified downloads remain cached.","janus version","janus plugin list")
        case strings.Contains(lower,"restored homebrew janus"),strings.Contains(lower,"offline plugin activation failed"),strings.Contains(lower,"homebrew recovery requires inspection"):
            return set("Upgrade activation failed.","Installation and recovery","Check the recovery details before retrying.","janus version","janus plugin list")
        case strings.Contains(lower,"release check failed"),strings.Contains(lower,"release signature download"):
            return set("Could not fetch release metadata.","GitHub release download","Check network and proxy settings in the account running Janus.","janus upgrade --diagnose")
        }
    }
    if path=="janus upgrade"&&strings.HasPrefix(text,"Homebrew did not finish, but Janus Core v"){
        return set("Homebrew stopped after installing Janus Core.","Homebrew upgrade","Check that your shell selects the verified Core. Run its upgrade command to finish any pending plugins.","janus version","janus plugin list","janus upgrade")
    }
    if path=="janus upgrade"&&strings.Contains(lower,"plugin upgrade incomplete"){
        return set("Core is current. Some plugins still need an update.","Plugin activation","Resolve the reported error and rerun the same upgrade command.","janus plugin list")
    }
    if path=="janus upgrade"&&(strings.Contains(lower,"prepare remote-approval:")||strings.Contains(lower,"prepare mobile-devices:")){
        return set("Upgrade stopped before installation.","Plugin preparation","Check the reported error and finish any active approval sessions. Retry the same upgrade command.")
    }
    if strings.Contains(text,"MOBILE_PLUGIN_DOWNLOAD:"){
        action:="janus plugin install mobile-devices"
        if path=="janus plugin upgrade"{action="janus plugin upgrade mobile-devices"}
        return set("Janus Mobile Devices download failed.","GitHub release download","Check the reported host and network or proxy settings, then retry:",action)
    }
    if strings.HasPrefix(text,"MOBILE_PLUGIN_"){
        return set("Mobile command unavailable.","Janus Mobile Devices","janus plugin info mobile-devices")
    }
    if path=="janus spawn sqlite"||path=="janus connect"||path=="janus profile"{
        switch strings.SplitN(text," ",2)[0]{
        case "LIVE_UNAVAILABLE:":return set("Live SQLite access is unavailable.","Mobile SQLite provider selection","Check the application’s debug registration or explicitly request an authorized snapshot. No database was copied.")
        case "APPROVAL_CANCELLED":return set("SQLite access was not approved.","Mobile SQLite authorization","Use an interactive terminal to review the request.")
        case "APP_EXPORT_UNAVAILABLE:","APP_UNAVAILABLE:","APP_NOT_DEBUGGABLE","NO_DATABASES:":return set("The app does not expose this database.","Mobile SQLite discovery","Select a debuggable Android app or an accessible iOS developer container with a Janus manifest.")
        case "WRITE_OUTCOME_UNKNOWN":return set("SQLite commit outcome is unknown.","Mobile SQLite write","Reconnect and check the affected rows. Do not repeat the statement automatically.")
        case "SQL_NOT_ALLOWED","READ_ONLY","READ_ONLY:":return set("SQLite operation denied.","SQLite statement policy","Use one supported statement. Snapshot sessions are always read-only.")
        case "SQL_EXECUTOR_UNAVAILABLE","BRIDGE_EXECUTION_FAILED":return set("Controlled SQLite execution is unavailable.","Mobile SQLite executor","Check the Android ABI or the app SQLite authorizer and progress callback build options.")
        case "BRIDGE_DISCOVERY_TIMEOUT","BRIDGE_UNAVAILABLE","BRIDGE_UNAVAILABLE:","PROTOCOL_ERROR":return set("Could not verify the Flutter SQLite bridge.","Flutter debug service","Check the selected debug build, local network permission and VM relay. No automatic fallback was attempted.")
        case "SNAPSHOT_TOO_LARGE","SNAPSHOT_INCONSISTENT","SNAPSHOT_INSUFFICIENT_SPACE","APP_EXPORT_UNAVAILABLE":return set("Could not import a consistent SQLite snapshot.","Snapshot import","Publish a new bounded application export and check available disk space.")
        case "SESSION_EXPIRED","TARGET_CHANGED","TRANSPORT_LOST":return set("Mobile SQLite session ended.","Session identity or transport","Check the device and app instance before reconnecting.")
        }
    }
    for code,advice:=range map[string]string{
        "APPROVAL_TIMEOUT":"Retry when ready and complete the native verification before it expires.",
        "APPROVAL_NOT_COMPLETED":"Retry and complete the native system prompt. This result does not distinguish cancellation, denial or an unavailable prompt.",
        "OPERATION_CANCELLED":"Retry only when ready to complete the native verification.",
        "CALLER_VALIDATION_FAILED":"Rebuild or reinstall the CLI and native helper together; keep signature verification enabled.",
        "KEYCHAIN_OPEN_FAILED":"Check that the login Keychain is available and unlocked, then retry.",
        "KEYCHAIN_LOOKUP_FAILED":"Check the saved account and login Keychain before retrying; do not delete device records to work around this error.",
        "KEYCHAIN_DELETE_FAILED":"The credential could not be deleted. Check Keychain availability and retry removal after resolving the reported macOS status.",
        "KEYCHAIN_READ_FAILED":"Check Keychain availability and native authorization, then retry.",
        "KEYCHAIN_SAVE_FAILED":"Check Keychain availability before retrying the save operation.",
        "CREDENTIAL_CHANNEL_FAILED":"Verify the CLI and native helper installation before retrying; do not pass passwords through shell arguments.",
        "NATIVE_CREDENTIAL_FAILED":"The helper did not provide a more specific reason. Verify the CLI/helper installation and retry with the native prompt visible.",
    }{if strings.Contains(text,"["+code+"]"){return set("Credential operation failed.","Native credential operation",advice)}}
    switch{
    case strings.Contains(lower,"unknown command"),strings.Contains(lower,"unknown flag"),strings.Contains(lower,"unknown shorthand flag"),strings.Contains(lower,"required flag"),strings.HasPrefix(lower,"accepts "),strings.HasPrefix(lower,"requires at least "),strings.HasPrefix(lower,"expected user@host"),strings.HasPrefix(lower,"use janus "),strings.HasPrefix(lower,"--"),strings.Contains(lower,"invalid agent type"),strings.Contains(lower,"invalid agent transport"),strings.Contains(lower,"instance must match"),strings.Contains(lower,"browser must be"),strings.Contains(lower,"idle timeout must be"),strings.Contains(lower,"port must be"),strings.Contains(lower,"invalid mysql tls"),strings.HasPrefix(lower,"expected janus "):
        var details []string;for _,line:=range strings.Split(text,"\n"){if !strings.HasPrefix(strings.TrimSpace(line),"Run 'janus help "){details=append(details,line)}};d.details=[]string{strings.Join(details,"\n")}
        return set("Command could not be started.","Command arguments","Correct the argument or option shown above. View this command's syntax:",help)
    case explicitCancellation(lower):
        d.title="Failed: "+strings.Join(strings.Fields(text)," ");d.canceled=true;return d
    case lower=="invalid mfa entry",lower=="mfa entry timed out":
        return set("Agent verification did not complete.","Agent MFA","Enter exactly six digits within 180 seconds. In a private terminal, press Enter to submit.")
    case lower=="mfa terminal unavailable":
        return set("Agent verification needs a private terminal.","Agent MFA","Check the signed helper version and use a foreground terminal with --input tty or a desktop with --input gui.")
    case strings.Contains(lower,"mfa entry cancelled or unavailable"),strings.Contains(lower,"authorization was not completed"):
        return set("Authentication was not completed.","Native verification","Retry with the native verification window visible. Cancellation and an unavailable prompt cannot be distinguished from this error.")
    case strings.Contains(lower,"keychain helper is missing"),strings.Contains(lower,"keychain helper is unavailable"):
        return set("Native helper is unavailable.","Local installation","Rebuild or reinstall Janus with its matching signed native helper; do not bypass caller verification.")
    case strings.Contains(lower,"unknown device"),strings.Contains(lower,"unknown target"),strings.Contains(lower,"device id or name not found"),strings.Contains(lower,"no matching devices"):
        return set("Device lookup failed.","Saved device lookup","Check the saved IDs and names, then retry with an exact match:","janus devices")
    case strings.Contains(lower,"ambiguous name"),strings.Contains(lower,"device name is ambiguous"):
        return set("More than one saved target matches.","Target selection","Use a full device or account ID instead of the ambiguous name:","janus devices","janus credential")
    case strings.Contains(lower,"name already exists"):
        return set("Rename failed: that name is already in use.","Unique name check","Choose another name. Names are compared without case sensitivity:","janus devices","janus credential")
    case strings.Contains(lower,"device no longer exists"),strings.Contains(lower,"device was removed"),strings.Contains(lower,"selection no longer exists"):
        return set("The selected device is no longer available.","Saved device lookup","Refresh the saved device list and select the intended device again:","janus devices")
    case strings.Contains(lower,"invalid device registry"),strings.Contains(lower,"unsupported device registry"),strings.Contains(lower,"trailing registry content"),strings.Contains(lower,"duplicate or empty device identity"):
        return set("The saved device registry could not be read safely.","Registry validation","Preserve the registry for diagnosis. Verify the installed Janus version and restore a known-good backup if available; do not delete the registry as a connection workaround.")
    case strings.Contains(lower,"no saved devices or accounts"):
        return set("Nothing to remove.","Saved target lookup","Check the current device and account lists:","janus devices","janus credential")
    case strings.Contains(lower,"no ssh terminal devices"),strings.Contains(lower,"no ssh devices"):
        return set("No saved SSH terminal is available.","Target selection","Register an SSH terminal first:","janus spawn --help")
    case strings.Contains(lower,"selector")&&(strings.Contains(lower,"non-interactive")||strings.Contains(lower,"not a terminal")):
        return set("Interactive selection is unavailable.","Target selection","Run in an interactive terminal, or supply an explicit ID/name as described below:",help)
    case strings.Contains(lower,"account not found"),strings.Contains(lower,"unknown account"),strings.Contains(lower,"no eligible"):
        return set("Account lookup failed.","Eligible account lookup","Check saved accounts and use an eligible account ID for this operation:","janus credential",help)
    case strings.Contains(lower,"device id or name must refer"),strings.Contains(lower,"device must be an a2x"),strings.Contains(lower,"device is not an a2x"),strings.Contains(lower,"a2x device required"),strings.Contains(lower,"require a mysql device"):
        return set("The selected device has an incompatible type.","Device type check","Check PLATFORM and TYPE, then select a device supported by this command:","janus devices",help)
    case strings.Contains(lower,"instance discovery failed"):
        return set("Agent instance discovery failed.","Agenux discovery over SSH","Check SSH connectivity and whether Agenux discovery is deployed on this host.","If the instance name is known, use --instance with that exact name. A new SSH connection may be needed after installing a subsystem.","janus spawn agent --help")
    case strings.Contains(lower,"no accessible agent instances"):
        return set("No accessible Agent instance was returned.","Agenux instance discovery","Ask the host administrator to verify instance availability and this SSH user's access. Do not change the saved identity to bypass access checks.")
    case strings.Contains(lower,"identity changed"),strings.Contains(lower,"identity differs"),strings.Contains(lower,"instance name does not match"),strings.Contains(lower,"differs from saved binding"),strings.Contains(lower,"named device type changed"),strings.Contains(text,"EXTERNAL_IDENTITY_MISMATCH"):
        return set("Agent identity verification failed.","Saved identity or external binding","Verify the selected instance and its identity with the owner before reconnecting. Do not automatically overwrite or remove the saved binding.")
    case strings.Contains(text,"STALE_CONTROL"),strings.Contains(text,"READ_ONLY_ATTACHMENT"),strings.Contains(lower,"terminal already attached"),strings.Contains(lower,"controlled by another terminal"):
        return set("Terminal control is unavailable.","Session control ownership","Refresh or reconnect to check the current controller. Use an explicit takeover only if you intend to transfer control; otherwise select another session.")
    case strings.Contains(text,"TOOL_CATALOG_MISMATCH"):
        return set("Control transfer was rejected.","Local tool compatibility","Use clients with the same explicit tool catalog. Do not silently broaden tool access to force a takeover.")
    case strings.Contains(text,"IN_FLIGHT"):
        return set("Control transfer is blocked by an in-flight operation.","Active tool call","Wait for the active call to finish, then explicitly request control again. Do not resubmit the task.")
    case strings.Contains(text,"HISTORY_SOURCE_DELETED"):
        return set("The history source was previously deleted.","Import tombstone check","Use another eligible source if needed. Do not remove the tombstone or automatically reimport this source.")
    case strings.Contains(text,"IMPORT_UNSUPPORTED"):
        return set("This history format cannot be imported.","History format validation","Check the supported import formats and source contents. Keep the original history intact; do not retry by discarding unsupported content.")
    case strings.Contains(text,"OUTPUT_RUN_MISMATCH"):
        return set("The saved output cursor belongs to a different run.","Terminal replay","Reconnect without the old replay cursor. Do not reuse sequence numbers from a previous run.")
    case strings.Contains(lower,"server does not advertise"),strings.Contains(lower,"does not support native agent terminal"),strings.Contains(lower,"no native terminal"):
        return set("The Agent does not provide the requested capability.","Server capability check","Check the instance's advertised capabilities and compatible Agenux version. Use a supported operation instead; a machine-only Agent cannot provide a native terminal.")
    case strings.Contains(lower,"stale ssh control socket"):
        return set("The SSH reuse socket is stale.","SSH master reuse","Stop reuse for this device with janus disconnect, then reconnect. Existing sessions are preserved by disconnect.","janus disconnect --help")
    case strings.Contains(lower,"socket owner mismatch"),strings.Contains(lower,"control path is not a socket"),strings.Contains(lower,"unsafe"),strings.Contains(lower,"insecure"):
        return set("A local security check failed.","Local ownership or permissions","Inspect the reported path and its ownership/permissions. Do not use sudo, broad permissions or an unverified socket to bypass this check.")
    case strings.Contains(lower,"ssh master creation failed"),strings.Contains(lower,"ssh master did not become ready"),strings.Contains(lower,"ssh session failed"):
        return set("SSH connection failed.","SSH transport","Review the SSH diagnostic above and check the target, port, network and native authentication prompt.","A local master check alone does not prove the remote host is responsive. The cause is not determined by an exit status alone.")
    case strings.Contains(lower,"browser host is not registered"),strings.Contains(lower,"invalid browser registration"):
        return set("Browser native communication is not ready.","Browser registration","Inspect the actual registration, then register the correct browser and extension ID:","janus browser list","janus browser install --help")
    case strings.Contains(lower,"extension directory must be new"):
        return set("Extension export failed.","Output directory creation","Choose a new directory. Do not delete an existing directory merely to overwrite the export.","janus browser export --help")
    case strings.Contains(lower,"no cached profile"),strings.Contains(lower,"metadata not cached"),strings.Contains(lower,"database list not cached"):
        return set("The requested profile is not cached.","Cached profile lookup","Refresh the selected device profile with --refresh; refresh may require native authentication.","janus profile --help")
    case strings.Contains(lower,"no website accounts saved"):
        return set("No website account is saved.","Account lookup","Add a website account using the native credential flow:","janus credential --help")
    case strings.Contains(lower,"cannot open website in selected browser"):
        return set("The website could not be opened.","Browser launch","Check that the selected browser is installed and the saved login URL is correct.","janus credential --help")
    case strings.Contains(lower,"release check failed"):
        return set("The release check failed.","Release metadata retrieval","Check network access and the reported HTTP status. A missing published release is also possible; do not treat this as an installed-version failure.")
    case path=="janus upgrade"&&(strings.Contains(lower,"release archive download")||strings.Contains(lower,"release checksum download")):
        return set("Could not download or verify the Janus release.","GitHub release download","Check your network and proxy settings. Retrying resumes a partial archive when supported.","janus upgrade --diagnose","janus upgrade")
    case path=="janus upgrade"&&strings.HasPrefix(lower,"prepare homebrew bottle"):
        return set("Could not prepare the Janus Homebrew bottle.","Homebrew bottle verification","Check the release bottle and its checksum for the requested version. The existing installation was left unchanged.","janus version")
    case strings.HasPrefix(path,"janus upgrade")&&(strings.Contains(lower,"ownership")||strings.Contains(lower,"development build requires")):
        return set("Automatic upgrade could not proceed.","Installation ownership or version","Use the installation's original package manager, or rebuild a development checkout. Do not overwrite an installation whose owner is unknown.")
    case strings.HasPrefix(path,"janus upgrade")&&strings.Contains(lower,"path selects"):
        return set("The upgraded version is not selected by PATH.","Active executable selection","Adjust PATH using the installation paths reported above, then check:","janus version")
    case strings.HasPrefix(path,"janus upgrade")&&(strings.Contains(lower,"upgrade failed")||strings.Contains(lower,"post-upgrade")):
        return set("Upgrade did not complete successfully.","Installation or post-upgrade verification","Inspect the installed version and the diagnostic before retrying; the installation may already have changed.","janus version")
    case strings.Contains(lower,"postgresql")&&strings.Contains(lower,"sqlstate 3d000"):
        return set("PostgreSQL database does not exist.","Database selection","Specify an existing database with -d NAME or --database NAME.")
    case strings.Contains(lower,"database connection failed"):
        return set("Database connection failed.","Database connection setup","Check the network, TLS configuration and native authentication prompt. This diagnostic does not identify which of those checks failed; do not disable TLS without confirming the cause.")
    case strings.Contains(lower,"checksum"),strings.Contains(lower,"signature"):
        return set("Verification failed.","Integrity or signature verification","Use a matching, verified release or rebuild the signed CLI and helper together. Do not disable integrity checks.")
    case errors.Is(err,io.EOF):
        return set("The connection closed before the operation completed.","Connection I/O","Check the remote service and connection status. Reconnect if needed; inspect task/query state before resubmitting an operation.")
    case errors.Is(err,context.DeadlineExceeded):
        return set("The operation timed out.","Operation deadline","Check service responsiveness and the native approval window, if one was requested. Verify the operation's outcome before retrying.")
    }
    var network net.Error;if errors.As(err,&network){return set("Network operation failed.","Network transport","Check the reported host, port and network route. A transport error does not establish whether authentication or a submitted operation succeeded.")}
    var file *os.PathError;if errors.As(err,&file){return set("Local file operation failed.","Local file access","Check the reported path, existence and access permissions. Do not delete or change ownership of unrelated files.")}
    // Keep unknown diagnostics intact, but do not invent a cause or a retry.
    d.actions=[]string{"The reported diagnostic does not establish a more specific cause. Check the detail above before retrying; do not automatically repeat a submitted operation."}
    return d
}

func explicitCancellation(message string)bool{
    switch message{
    case "mfa entry cancelled":return true
    case "device selection cancelled","device selection canceled","credential selection cancelled","credential selection canceled","account selection cancelled","account selection canceled","terminal selection cancelled","terminal selection canceled","session selection cancelled","session selection canceled","instance selection cancelled","instance selection canceled","session operation cancelled","session operation canceled","operation cancelled","operation canceled","context canceled":return true
    }
    return false
}
