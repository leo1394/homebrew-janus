[English](README.md) | [简体中文](README-ZH.md)

<img src="assets/logo.png" alt="Janus Confidential CLI logo" width="64">

# Janus Confidential CLI

Manage SSH hosts, PostgreSQL and MySQL databases, remote AI Agents and integrated Agent CLI accounts with native authentication.

- **Device profiles contain no passwords.** Janus uses system-protected credential storage.
- **Safer Agent CLI accounts.** Enter passwords in a Janus dialog or a private terminal. Agents use authorized sessions.
- **Authenticate once per master on macOS.** Later sessions reuse the live SSH master.
- **Stop reuse without breaking work.** `disconnect` preserves established sessions.
- **A2X-compatible Agents.** Connect to any Agent that follows the [A2X protocol specification](https://github.com/leo1394/A2X).

## macOS requirements

macOS 14+ (Apple Silicon or Intel), system OpenSSH, and an available login Keychain. Local authentication requires access to the system UI.

## macOS installation

### Homebrew (recommended)

Install with Homebrew without compiling locally. Homebrew fetches the [lightweight tap](https://github.com/leo1394/homebrew-tap) and the prebuilt release.

```sh
brew install leo1394/tap/janus
janus version
```

If you installed `leo1394/janus/janus`, keep the original tap and run `janus upgrade`. No reinstall is required.

The tap checks stable releases every 15 minutes. New versions appear in Homebrew after the [distribution checks](https://github.com/leo1394/homebrew-tap/actions/workflows/update.yml) pass.

### Standalone installation without Homebrew

The [installer](https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh) is shared with Ubuntu. It downloads and verifies the binary for your architecture.

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh -o janus-install.sh &&
  bash janus-install.sh --prefix "$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
export MANPATH="$HOME/.local/share/man:${MANPATH:-}"
janus version
```

Use `--version X.Y.Z` to select a version. Add the export lines to your shell profile to keep these settings in new terminals.

The standalone installer registers the Janus skill for supported agents found on PATH. After installing with Homebrew or adding another agent, run `janus skill install`. Existing custom skills are preserved. The skill reads its guide from the installed CLI, so upgrades take effect automatically.

`janus skill install` scans PATH for Pi, OpenCode, Codex, Claude Code, DeepSeek Harness, Antigravity CLI, Grok Build, Kimi Code, CodeBuddy, ZCode and Cursor Agent. Agents that share a skills directory get one copy.

To export the standard skill for local installation, run `janus skill install --output ./skills`. This skips PATH discovery and writes only `./skills/janus-confidential/SKILL.md`. Import the `janus-confidential` folder with your agent manager. Ensure the agent can run `janus skill guide` in its execution environment.

## Ubuntu quick start

Ubuntu 24.04 Server and Desktop use the same installer on amd64 and arm64. It requests administrator authorization when needed.

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh -o janus-install.sh &&
  bash janus-install.sh
janus version
```

If you already have a verified Linux package, run `bash install.sh` from its extracted directory. Replace the example account and host when enrolling a device.

```sh
janus spawn developer@staging.example.com -p 22
janus devices
janus connect ID
```

Janus requests administrator authorization during setup and enrollment. Choose phone approval on Server or local authentication on Desktop. For first-time private phone pairing, scan the invitation in Janus Approval on the same Tailscale network with HTTPS enabled. Confirm public hostname disclosure before certificate issuance. Run `janus approval pair` before the displayed expiry to refresh the pairing. Check the server fingerprint independently and enter and confirm the SSH password. Each connection requires fresh authorization.

Use `janus approval set ID`, `janus rotate ID`, `janus remove ID` and `janus upgrade` to manage approval, rotate a verified password, remove a device and credential, or upgrade. See the [Ubuntu guide](deploy/ssh/README.md).

## Enroll from a remote Mac runner

Use a private interactive terminal on the runner under the macOS account that runs Janus.

```sh
janus spawn --input tty builder@example.com -p 3233
janus rotate --input tty DEVICE_ID
janus spawn mysql analyst@db.example.com --input tty --no-client
janus spawn pg analyst@db.example.com --input tty --no-client
janus credential --add iam --iam-host iam.example.com --environment test --username USER --input tty
```

Use `--input auto|gui|tty` with `spawn`, `connect`, `rotate` and `credential`. The default `auto` selects the local desktop dialog or the foreground terminal for SSH and headless sessions. Use `gui` or `tty` to choose explicitly. Cancellation and input errors end the attempt.

The Janus CLI and native helper use English by default in both input modes. Authentication instructions and buttons provided by macOS may follow the system language.

Verify a new SSH host's SHA-256 fingerprint independently before typing `yes`. Enter a new password twice within 180 seconds with echo off. Press Ctrl-C to cancel. For database certificate or plaintext warnings, check the details before typing `once` or `remember`. Enter cancels. Avoid recorded, shared, CI and agent terminals. Janus does not accept new passwords through arguments, environment variables or stdin pipes.

If the macOS login Keychain is locked, Janus prompts to unlock it during interactive enrollment, rotation or an SSH, MySQL or PostgreSQL connection. Desktop mode uses the system dialog. After you confirm in a terminal, Janus first requests an unlock from macOS without supplying a password. If macOS still needs a password, enter the **runner account's login Keychain password** once with echo off. Confirmation and unlock share a 60-second deadline. Wait for the separate device prompt before entering a device password. Cancellation, timeout or failure stops the attempt. Janus does not retrieve a cached administrator password or save the login Keychain password. macOS controls how long the Keychain stays unlocked.

For device passwords, `PASSWORD_MISMATCH` means the two entries differed, `INPUT_TIMEOUT` means the prompt expired, `INPUT_CANCELLED` means entry was cancelled, and `INVALID_INPUT` indicates unsupported characters or excessive length.

The terminal echoes `yes`, `once`, `remember` and your `[Y/n]` choice. Enter accepts the unlock default and cancels trust prompts. If 0.6.2 reports `KEYCHAIN_UNLOCK_FAILED` on a remote Mac, run `security unlock-keychain "$HOME/Library/Keychains/login.keychain-db"` in the same private interactive terminal. Enter the password only at the system prompt. After unlocking, retry the original command.

Input selection leaves existing approvals unchanged. Local authentication still requires access to the Mac. Configure phone approval for supported devices in advance for subsequent remote access. If a noninteractive request returns `KEYCHAIN_LOCKED`, unlock the login Keychain on the Mac before retrying. Website passwords still use the native UI.

## First connection on macOS

You need an SSH account that accepts password authentication and a reachable host:

```sh
janus spawn builder@example.com -p 3233
# Verify the host fingerprint independently and enter the password.
# Exit the remote shell to return here; the master stays reusable.
janus devices
janus rename builder@example.com 'Build Server'
janus connect 'Build Server'
```

The table contains `ID NAME PLATFORM TYPE APPROVAL CONNECTED READY`. SSH rows have
`PLATFORM=terminal` and `TYPE=ssh`. The word `terminal` is a platform label.

For network devices, `CONNECTED` reports whether a local connection can be reused. `READY` independently checks for a MySQL greeting, a PostgreSQL SSLRequest response or an SSH identification string for SSH and A2X. Probes never read credentials, log in, run SQL or check individual agent instances.

Each listing checks each protocol, host and port combination once, with up to eight concurrent probes. A valid response within one second gives `✔︎`. A failed or timed-out probe gives `✘`. Probes cut short by the overall 1.5-second network budget show `-`. JSON uses `true`, `false` and `null` respectively.

### Plugin versions

Run `janus upgrade` to update Core and installed plugins with one confirmation. Finish active approvals and sessions first. On Ubuntu, Janus downloads and verifies all components using the caller's network settings before requesting administrator authorization in the terminal. The installer verifies the signature independently without fetching the release again. `--yes` skips only the confirmation, not system authorization.

```sh
janus upgrade --check
janus upgrade --diagnose
janus upgrade --download-only --output update.janus
janus upgrade --offline update.janus
```

`--check` lists updates. `--diagnose` checks the proxy configuration, release metadata and download endpoint without printing proxy URLs or passwords. `--download-only` saves a signed package without installing or overwriting an existing file. Match the OS, architecture, installation method, tap and required plugins. Stage on the target while online to retain Homebrew indexes and macOS notarization tickets. Clients through 0.6.1 need a one-time update through the original installation channel. Earlier releases lack the signature required for offline installation.

If a plugin fails after Core updates, rerun the same command to finish. This also works after updating Core directly through Homebrew. Check versions with `janus plugin list`. The individual plugin commands remain available for maintenance.

### Remote approval on macOS and Ubuntu

Use `janus plugin list` or `janus plugin info remote-approval` to check the service. Local approval is built into Janus Core. The optional `remote-approval` plugin handles phone pairing, notifications and remote decisions. Core retains policy enforcement, signature verification and connection ownership. See [installation, offline bundles and migration](deploy/approval/PLUGIN.md).

### Approval host transport on Ubuntu and macOS

Use `sudo janus approval transport show` with the matching running approval service. Set `private`, `relay` or `dual` with `sudo janus approval transport set dual`. Changes require an idle service and automatically restart it. Use `--private-address`, `--private-bind`, `--private-port` or `--private-endpoint https://host:port` to update the private listener. Changing the private address, port or relay origin suspends phone approval until the original phone scans a new invitation. Mode-only changes preserve pairing. See the host policy setup for relay registration, protected configuration and the macOS pilot binary path.

### Per-device approval on macOS

Relay, Push Gateway and the standalone APNs service now live in the separate `janus-app-notifications` project, with Docker Compose and systemd deployment options.

Phone approval defaults to private Tailscale access. With the self-hosted Janus Approval Relay pilot enabled, use `janus approval pair --transport relay --inline` for a one-time QR invitation. The iPhone can pair without Tailscale and retain its private connection option.

Use matching signed builds of the CLI and helper. Older installations do not enforce these policies. Run `janus approval show ID_OR_NAME [--json]` to inspect a policy. Disconnect a reusable connection before changing it. Run `janus approval set` and use Space to toggle devices, A to select all and Enter to confirm. Choose one mode for the selection. Disabled modes are marked `[-]` in red with setup guidance. Quorum requires at least two distinct paired phones.

The Mac desktop uses the system owner authentication dialog by default. Over SSH, explicitly use `janus approval set --input tty` in a private foreground terminal. Review the targets before entering the current local Mac account’s login password at the hidden prompt. The signed helper verifies it once through Open Directory without saving it. Unlocking the login Keychain is a separate step and cannot authorize a policy change. Connection approval requirements remain independent.

```sh
janus approval set --input tty
janus approval set DEVICE_A DEVICE_B --mode either --input tty
```

Janus checks all selected devices before writing and attempts to restore earlier policies if a write fails. If recovery fails or the command is interrupted, inspect each device with `janus approval show ID`. Multiple devices return a JSON array with `--json`.

Saved MySQL, PostgreSQL, SSH and A2X connections default to `local`. Choose `remote` for phone only, `either` for the first valid decision, or `both` to require the Mac and phone on the same request. Write access, credential changes, host trust and Agent MFA retain their separate checks. Mobile plugin devices are outside this policy.

Before switching to a phone approval mode, run `janus approval transport show`. At least one enabled channel must have a notification address. Use `sudo janus approval transport set private --private-endpoint https://host.example:28443` with your certificate hostname and port, or `sudo janus approval transport set relay --relay-origin https://relay.example` with your registered relay origin. Pair the original phone again after changing addresses. An unavailable service or missing address leaves the policy unchanged. Switching back to `local` works offline.

With the Mac approval service running, pair the primary phone using `janus approval pair --inline`. For additional phones use `janus approval pair --phone-ip TAILSCALE_IPV4 --inline`. Review `janus approval approvers` before setting `janus approval set ID_OR_NAME --mode quorum --threshold 2`. Choose a subset with `--approvers FINGERPRINT_1,FINGERPRINT_2`. Single-phone modes default to the primary. Quorum snapshots all paired keys by default, requires 2–16 distinct phone signatures and excludes the Mac. An administrator must verify separate ownership of each phone. A signed refusal before the threshold ends the request. Phone requests expire after 120 seconds. Pairing another phone never adds it to an existing policy.

`janus approval approvers` lists the phone role (`Primary` or `Secondary`), pairing endpoint, signing key fingerprint and local label. The endpoint is `gateway` for gateway pairing or a Tailscale address for private pairing. The fingerprint normally shows the first 16 hexadecimal characters of the public key’s SHA-256 digest. Pairing does not supply a phone name or model.

```sh
janus approval approvers label FINGERPRINT "Work iPhone"
janus approval approvers clear-label FINGERPRINT
```

Replace `FINGERPRINT` with the displayed value. Labels apply only on this Mac and follow the full public key fingerprint. Check and relabel a replacement key. Use fingerprints for policy changes.

## Architecture

### Core modules and optional plugins

Janus Core includes SSH, A2X Agent, MySQL, PostgreSQL and CLI IAM. To connect to Android or iOS devices or inspect a mobile app's SQLite database, install the mobile device manager on your Mac with `janus plugin install mobile-devices`.

![Janus Core manages devices, sessions, credentials and plugins. The diagram shows built-in services and the mobile-devices and remote-approval plugins.](assets/architecture-modules-en.png)

[View SVG](assets/architecture-modules-en.svg) · [High-resolution PNG](assets/architecture-modules-en.png) · [Mermaid source](assets/architecture-modules-en.mmd)

### Connections and authorization

Janus runs on macOS. Follow the purple arrows from each caller to the Go command and session component that handle its request. Teal arrows lead to the target resources. Dashed gold lines connect the local dependencies below, including private storage, the native Swift helper and macOS Keychain.

![Janus access architecture. Terminal users reach SSH hosts and mobile SQLite. Personal sessions and delegated tasks take separate paths to Agenux. Managed sessions access MySQL or IAM. Browser extensions fill verified forms.](assets/architecture-en.png)

[View SVG](assets/architecture-en.svg) · [High-resolution PNG](assets/architecture-en.png) · [Mermaid source](assets/architecture-en.mmd)

<details>
<summary>Trace each request path and its authorization scope</summary>

The [entry point](cmd/janus/main.go) calls [pkg/cli.New](pkg/cli/root.go) to register commands and assemble the runtimes.

| Request path | Runtime and permissions |
| --- | --- |
| [Devices and profiles](pkg/cli/profile.go) | The [registry](internal/store/) and [mobile history](internal/mobile/history.go) support offline lookup. `devices --mobile` matches SQLite targets by phone ID. Phone availability alone grants no database access. |
| [SSH terminal](internal/ssh/runtime.go) | Janus reuses an OpenSSH master and hands interactive terminals to system SSH. `disconnect` stops new sessions while existing channels can finish. |
| [Personal agent sessions](pkg/cli/agent.go) | An [SSH channel](internal/ssh/subsystem.go) reaches Agenux via subsystem or stdio. The [desktop bridge](pkg/cli/desktop_bridge.go) streams newline-delimited JSON. [Exclusive recovery tokens](pkg/cli/session_keychain.go) are scoped by device, instance, principal and session. [Local MCP tools](internal/mcpshare/) require an explicit allowlist. |
| [Delegated tasks](pkg/cli/agent_service.go) | `janus agent service` holds one authenticated connection with [separate owner and delegate sockets](internal/agentservice/service.go). `janus agent a2x` exposes one existing grant over [loopback A2A](internal/a2ahttp/). Agenux checks grants and task ownership. Grant IDs and session IDs have distinct roles. |
| [Managed sessions](internal/sessionserve/serve.go) | `session serve` routes a saved resource to [CLI identity](internal/cliprovider/) or [PostgreSQL and MySQL](internal/sessionserve/mysql.go). Reads reuse a connected database owner. Only MySQL supports writes, which require separate approval for a specific database. Leases end on disconnect, idle expiry or revocation. |
| [Mobile SQLite](internal/mobilesqlite/session.go) | Janus selects a Flutter debug bridge, Android worker or consistent snapshot per database. Access starts read-only. Only eligible native Android connections can request separate write approval. SQLite is outside `session serve`. |
| [Browser extension](browser-extension/) | Chrome or Edge launches the [local host](internal/website/host.go) through [Native Messaging](pkg/cli/browser.go). The host checks the site and document before the extension fills the form. |

The [Swift helper](native/) uses macOS Keychain for account passwords and exclusive recovery tokens. Janus keeps device metadata and profiles in private local storage. Exported grant files contain credentials and are created separately at caller-selected paths with mode `0600`.

</details>

## Agent connections

The remote host must run an Agenux server:

```sh
janus spawn agent user@example.com -p 7263
janus connect agent-device-name
janus connect agent-device-name --empty
# To connect through the system SSH server:
janus spawn agent user@example.com -p 22 --agent-transport stdio
```

New agent devices default to `subsystem`; use `--agent-transport stdio` when needed. Run `janus spawn agent TERMINAL_ID` or `janus spawn agent TERMINAL_NAME`, or omit the target to select a saved SSH terminal. Other device types are rejected. Its account, host and port are reused; an existing matching agent follows the normal connect flow. Saved devices retain their transport.

`connect` selects the connection adapter from the device type; `--empty` starts a
new Agent session. Interactive instances open the Agent's terminal interface;
task-only instances use the local connection service. Agent devices show
`PLATFORM=a2x`, with their type verified by the remote server.

Use `janus agent session history DEVICE SESSION_ID | less` to page through Pi and OpenCode conversations when the server advertises `session.history`. Set a title with `janus agent session rename DEVICE SESSION_ID "New title"`.

Agent terminals default to `--mouse auto`. With viewport v1, scroll with a wheel,
trackpad or Page Up / Page Down in a separate screen. Earlier agent messages load
above terminal history when available. A dim divider marks the start of terminal
output. User prompts stay literal. Assistant replies support headings, lists,
bold text and code blocks. Set `NO_COLOR` to disable message styling.
New output waits below your reading position.
Press End or scroll down to resume live input. While browsing, typing and pastes
stay local. Viewers can browse without taking control.

Press Ctrl+] then m to cycle through auto, local and agent mouse handling.
Use `--mouse local` for native selection, copy, paste and context menus (⌘C and
⌘V on macOS), or `--mouse agent` to forward mouse reports while live. Page keys
work in all three viewport modes. Ctrl+C still reaches the agent while live.

Older servers and windows larger than 400 columns or 160 rows at open use the
original terminal stream, with local selection by default. Set
`JANUS_DISABLE_VIEWPORT=1` to force that behavior. Ordinary SSH is unchanged.

To stop or delete sessions in the agent session picker, type y and press Enter.
Press Enter on an empty line or Esc to cancel.

On macOS, use `janus connect AGENT_ID --input tty` for Agent MFA in a private
foreground terminal. The six digits appear as you type. Use Backspace to edit,
Ctrl-U to clear, Enter to submit or Ctrl-C to cancel. Janus clears the digits
from the input line and does not save the code. Terminal recordings can retain it.
The default `auto` uses a dialog on the local desktop and terminal input over
interactive SSH. Use `--input gui` to request the dialog. Saved SSH credential
approvals still apply.

Local MCP tools are not shared unless explicitly
allowed with `--share-mcp`. Machine calls use `janus agent info|status|send` and
return JSON. Available capabilities depend on the remote Agent server.

## Commands

<table>
<tr><th width="320">Command</th><th>Purpose</th></tr>
<tr><td><code>devices&nbsp;[--list|--json]&nbsp;[--mobile]</code></td><td>List SSH, PostgreSQL, MySQL and agent devices. Add <code>--mobile</code> to include Android, iOS and saved SQLite devices.</td></tr>
<tr><td><code>spawn&nbsp;USER@HOST&nbsp;[-p&nbsp;PORT]</code></td><td>Register a new SSH device only after authentication and a successful master check. Failed reconnects preserve existing devices.</td></tr>
<tr><td><code>spawn&nbsp;pg&nbsp;USER@HOST</code></td><td>Register a PostgreSQL device and open an interactive session</td></tr>
<tr><td><code>spawn&nbsp;mysql&nbsp;USER@HOST</code></td><td>Register a MySQL target and account; verify TLS and open a SQL session</td></tr>
<tr><td><code>spawn&nbsp;agent&nbsp;USER@HOST</code></td><td>Register and connect to a remote Agent</td></tr>
<tr><td><code>connect&nbsp;[ID|NAME]&nbsp;[--empty]</code></td><td>Connect to SSH, PostgreSQL, MySQL or an Agent; omit the target to select a device</td></tr>
<tr><td><code>disconnect&nbsp;[ID|NAME&nbsp;...]</code></td><td>Stop master reuse; keep existing sessions; no argument opens the selector</td></tr>
<tr><td><code>bridge&nbsp;[ID|NAME]</code></td><td>Bridge desktop clients to authenticated A2X/Pi sessions using newline-delimited JSON; omit the target to list agent devices</td></tr>
<tr><td><code>remove&nbsp;[ID|NAME&nbsp;...]</code></td><td>Select devices or accounts when omitted; reject ambiguous names and referenced accounts; MySQL retains its account. PostgreSQL requests credential removal approval</td></tr>
<tr><td><code>credential&nbsp;--rotate&nbsp;ID|NAME</code></td><td>Rotate credentials by account or device ID/name and preserve the old item</td></tr>
<tr><td><code>credential&nbsp;[--json]</code></td><td>List accounts; --edit verifies a replacement password; --remove deletes an unreferenced account</td></tr>
<tr><td><code>session&nbsp;list|close|revoke</code></td><td>List or terminate managed PostgreSQL, MySQL and CLI account sessions</td></tr>
<tr><td><code>rename&nbsp;ID|NAME&nbsp;NEW_NAME</code></td><td>Change the unique, case-insensitive display name. SQLite filenames stay unchanged. Quote existing names with spaces. New names can span multiple words.</td></tr>
<tr><td><code>help&nbsp;[command]</code>,&nbsp;<code>--help</code></td><td>Help without application initialization</td></tr>
<tr><td><code>version</code>,&nbsp;<code>--version</code></td><td>Show version and build date</td></tr>
<tr><td><code>upgrade&nbsp;[--yes]</code></td><td>Upgrade Core and installed plugins together</td></tr>
</table>

`upgrade` never silently approves non-interactive updates or downgrades. For Homebrew installs, Janus downloads the release bottle, checks its SHA-256, tap ownership and executable architecture, then asks Homebrew to install the local file. No tap update or clone is needed. Upgrades stop if a matching bottle is unavailable.
Standalone upgrades verify release checksums and update the CLI, helpers, manuals and completions together. Manually installed `PREFIX/bin/janus` binaries can initialize installer metadata. Source builds need a rebuild.

## Usage notes

Agent spawning discovers instances accessible to the SSH user: one connects directly, multiple open a selector. Use `--instance NAME` to select a fixed route without fallback. Discovery requires updated Agenux support; saved devices retain their instance binding.

- SSH passwords stay in macOS Keychain, never in configuration or logs. Password authentication is currently supported.
- Use `janus rotate ID|NAME` (equivalent to `janus credential --rotate ID|NAME`) to enroll a replacement credential; it is selected only after verification succeeds, and the old item is retained.
- `disconnect` and `remove` support multiple devices and a multi-select picker. Individual failures do not stop other operations; active terminal sessions remain open.
- Agent devices and recovered credential records require 0.1.6 or later.
- Installation includes shell completion and `man janus`. See `janus help` for command details.


## Database instances and sessions

PostgreSQL and MySQL identify a device by engine, login, case-normalized host and port. Each device links to an account, a Keychain credential and one TLS policy. Selecting a database affects only that session.

```sh
janus connect DEVICE_ID -d orders
janus connect DEVICE_ID --database reports
janus session list
janus profile DEVICE_ID --refresh
janus profile DEVICE_ID -d orders --json
```

The offline profile lists database access, scope and observation status in `instance.databases`. Only explicit refresh checks live state. Active means a session has selected that MySQL database or a PostgreSQL connection is available for reuse. UNKNOWN means there is no reliable access observation. Refresh collects PostgreSQL details from connected databases. Use `-d NAME --refresh` for another database. MySQL refresh summarizes database grants. Add `--show-all --refresh` for table directories.

Janus groups compatible legacy records on read and saves the migration on the next registry write. The first registered ID and name remain primary. The other IDs and names still work for connect and profile. Credential or TLS conflicts remain separate and require an explicit device ID. Use the primary ID to rename or remove a device. Refresh any cache that no longer matches the instance.

## PostgreSQL

```bash
janus spawn postgres analyst@db.example.com -d app --tls verify --ca ./ca.pem --no-client
janus devices
janus rename DEVICE_ID pg_test
janus connect pg_test -d app
janus profile pg_test --refresh
janus profile pg_test --database app --schema public --table orders --refresh
janus profile pg_test --json
janus disconnect pg_test
```

`spawn postgresql` also accepts `postgres` and `pg`. The default port is 5432. Use `-d` or `--database` to select a database. Without either flag, `spawn` tries the login role's name first. Only a missing database (SQLSTATE `3D000`) triggers one attempt at `postgres`. An explicit name, authentication failure, permission denial or network error never triggers a switch. Janus saves the device after successful authentication.

Every successful `spawn`, `connect` or `\c` switch refreshes the databases that allow connections and grant CONNECT to the current user. Explicit `-d`, `--no-client` and reused connections also refresh the list.

`janus connect DEVICE_ID` checks the live list before choosing. One database opens directly. Multiple databases open a searchable picker (press `/`) or require `-d NAME` in non-interactive mode. A failed lookup never selects from stale data. View the last observation offline with `janus profile DEVICE_ID` or add `--refresh` to update it.

A PostgreSQL device is identified by login, host and port, for example `analyst@db.example.com:5432`. The `-d` option on `spawn` and `connect` selects a database for that connection only. Changing databases or renaming the device keeps its ID, Keychain credential and TLS settings. Rotate the credential with `janus credential --rotate DEVICE_ID`. Removing the last PostgreSQL device for a login requires approval to delete its selected Keychain credential.

Use `--tls verify` or `--ca` for strict validation. The default `auto` verifies first. Trusting a certificate fingerprint or allowing plaintext after an explicit TLS refusal requires separate confirmation. Check the fingerprint independently. `--tls disabled` explicitly selects plaintext.

End one SQL statement with `;`. Use `\?` for help, `\l` for databases, `\dn` for schemas, `\dt` for tables, `\dv` for views, `\d public.orders` for columns, `\du` for roles, `\x` for vertical output and `\q` to exit. `\c NAME` switches to another accessible database on the same device after the current transaction ends. Failed switches preserve the session. Results are limited to 1,000 rows or 1 MiB of values.

`profile` reads cached metadata offline. `--refresh` collects server, TLS, role, schema, visible tables, column grants and row security without sampling business rows. Grant summaries cover the observed scope. Transaction read-only status and Janus authorization are separate. [Managed PostgreSQL sessions](docs/cli-integration.md#7-postgresql) are read-only.

## MySQL

```sh
janus spawn mysql reader@db.example.com -p 3306 -d analytics
janus connect DEVICE -d orders
janus credential --json
janus credential --rotate ACCOUNT
janus session list
janus session close SESSION_ID
```

MySQL opens without a default database when you omit `-d`. Run `SHOW DATABASES;` and `USE orders;` to choose one within that session.

Janus stores passwords in Keychain. New devices default to `--tls auto`, which checks system trust and the server address first.

- For a private certificate or address mismatch, verify the SHA-256 fingerprint independently with the administrator. Trust Once and Trust and Remember keep the connection encrypted. A changed certificate requires fresh approval. Expired certificates cannot be approved.
- Janus offers plaintext only when the server does not advertise TLS and no certificate is pinned. Plaintext can expose credentials and data. Cancellation or timeout stops the connection.
- Once covers the current connection and its shared sessions. Remember saves the decision for this device after successful login. Saved devices reuse their settings. To try upgrading a saved plaintext device, repeat the same `spawn mysql` command with explicit `--tls auto`.
- Use `--tls verify` or `--ca /path/to/ca.pem` for strict validation. An IP connection requires a matching IP subject alternative name (SAN) under strict validation. A CA cannot correct an address mismatch. Explicit `--tls disabled` selects plaintext.

Each SQL session owns a separate connection.
Terminate SQL with `;`, exit with `\q`; results are JSON.
`disconnect` preserves existing transactions but stops new sessions. `session close/revoke` terminates a SQL session.
Removing a MySQL device retains its account; use `credential --remove ACCOUNT` after removing its references.
A verified password replacement revokes the account's existing SQL sessions. Agents can use `janus session serve` with a connected MySQL device. Writes require separate approval for a specific database. The browser extension handles website form filling.

## Agent CLI accounts

Use a CLI identity and access management (IAM) service compatible with the Janus sign-in API. Replace the example host, environment and username, then verify the destination before entering the password.

```sh
janus credential --add iam --iam-host iam.example.com --environment test --username USER --json
```

Give the returned `resourceID` to a Janus-integrated CLI. It uses `janus session serve` to request native authorization, inspect identity and revoke the session. Janus keeps passwords in Keychain and holds tokens in memory. Business APIs require separate integration.

When upgrading from 0.2.11 or earlier, a legacy account may return `credential_rotation_required`. Check the saved host with `janus credential`, then run `janus credential --rotate ACCOUNT_ID` and verify the account. The account ID stays the same.

For integration details, see the [Agent CLI integration guide](docs/cli-integration.md).

## Website accounts

Save website passwords in native Janus dialogs, then approve filling through the Chrome/Edge extension. Passwords stay out of AI conversations; filling does not automatically submit or prove a successful login.

```sh
janus browser export ./janus-browser-extension
# Load the directory as an unpacked extension, then copy its extension ID.
janus browser install --browser chrome --extension-id EXTENSION_ID
janus credential --add website --domain example.com --username alice
janus credential --connect ACCOUNT_ID
```

The first implementation supports ordinary HTTPS login forms. Recovery stages a separate password until you test it and explicitly confirm login. `janus session close|revoke` ends Janus authorization, not the website's cookies. See the [browser integration guide](browser-extension/README.md); store distribution and real-site acceptance are pending.

## Device profiles

`janus profile [ID|NAME]` shows cached device information without connecting.
`janus devices --mobile` and `janus profile MOBILE_ID --refresh` update the OS version, build number, make and model. Authorized Android phones also report the API level, security patch date and CPU architecture. Offline queries use the last known values. Xcode may report cached versions for paired iPhones.
Use `janus profile --mobile` to select a cached Android, iOS or SQLite profile. You can also pass a Janus device ID, unique name, iOS UDID or recorded Android serial directly. iOS profiles include the UDID (JSON field `udid`). Use `--refresh` for current phone status. SQLite profiles include the parent phone, application and cached schema.
Use `--refresh` to collect through an authorized connection, or `--json` for structured output.
Connections collect SSH system/resources, A2X-declared agent capabilities and MySQL database names, table/view directories and comments.
MySQL column and index details are collected on demand with `--database NAME [--table NAME] --refresh`;
business rows and credentials are never included. Models not reported by an agent remain unknown.

MySQL profiles summarize SELECT, INSERT, UPDATE and DELETE grants for the account, database or table. `MySQL data access` shows `READ-ONLY`, `READ-WRITE`, `WRITE-ONLY`, `NONE` (none of these grants) or `UNKNOWN` (insufficient information). With `limited scope`, grants vary by object. Check the listed operations and the specific table. Schema privileges and server read-only settings appear separately. Agent writes still require database-specific approval.

Run `janus profile DEVICE_ID --refresh` for the account overview. Add `--database app --table orders` to refresh a specific table. With `--json`, each section includes a `data.access` summary. Janus never tests writes or saves raw grant statements.

## Development

Source builds require Go 1.26+ (or a newer version required by your macOS) and Xcode Command Line Tools with Swift.

```sh
go test ./...
make build
./build/bin/janus --help
```

Install a local build with `./install.sh --local build --prefix "$HOME/.local"`.
Runtime validation has been performed on Apple Silicon; Intel and other supported macOS versions have not received hardware acceptance testing.

## License

Apache License 2.0. See [LICENSE](LICENSE). Third-party notices retain their original licenses.

Account IDs use `janusacc-xxxx-xxxx-xxxx-xxxxxxxxxxxx` (36 characters, with a random hexadecimal suffix). Device and account IDs are checked for uniqueness together. Legacy account IDs remain accepted; existing Keychain mappings are preserved. Use `janus remove ACCOUNT_ID` or `janus credential --remove ACCOUNT_ID` to delete an unreferenced account.

## Mobile devices

The `mobile-devices` plugin runs on your Mac and manages Android and iOS devices and mobile SQLite databases. Homebrew and standalone installs include Core and its native helpers. Upgrades preserve device IDs, history and SQLite registrations. Confirm the download at first interactive use or install explicitly.

```sh
janus plugin list
janus plugin install mobile-devices
janus plugin info mobile-devices
janus upgrade
janus plugin rollback mobile-devices
janus plugin remove mobile-devices
```

Janus downloads the native macOS architecture and verifies SHA-256, Developer ID, notarization and protocol compatibility. Removal keeps registered devices. Open sessions retain their version. Plain `devices`, help and completion never launch the plugin. Missing plugins return `MOBILE_PLUGIN_REQUIRED` in scripts, agent sessions and JSON mode. Set `JANUS_NONINTERACTIVE=1` to suppress install prompts in automated terminals. Mobile targets never fall back to SSH.

Plugin downloads and `janus upgrade` use macOS `/usr/bin/curl`. Janus makes up to five attempts with randomized exponential backoff and shows progress on terminal stderr. Repeating the command can resume an interrupted download when the server supports byte ranges. Janus checks release metadata online and verifies SHA-256 before reusing a cached archive. It keeps one verified archive per component and architecture under `~/Library/Caches/Janus/downloads/`.

Use `make package-mobile` for both plugin architectures or `make package` for Core and plugins. Development builds retain Go debug information. Release builds strip it. Build with `-tags janus_no_plugins` to disable plugin downloads and execution. Ad-hoc builds are for isolated tests and cannot pass production installation checks.

Mobile discovery is opt-in and requires ADB and/or Xcode CoreDevice. Devices use stable UUIDs (native serials remain accepted as input); verified USB and wireless transports merge, with available USB preferred. iOS device shells are unavailable. Authorized SQLite sessions are supported separately.

```sh
janus devices --mobile
janus connect --mobile
janus connect DEVICE_SERIAL
janus pair DEVICE_SERIAL
janus pair --platform android --pair-address 192.0.2.10:37123 --address 192.0.2.10:40123
janus install --target ./app.apk --device DEVICE_SERIAL
```

`pair` verifies identity after probing known endpoints; ping alone never authenticates a device. Pairing codes stay in the interactive ADB prompt. Wireless history is private and scoped to known Wi-Fi context; unavailable Wi-Fi identity disables automatic history matching. `install` reuses Ferrie from PATH or downloads the SHA-256-verified Ferrie 0.2.8 binary into the private Janus cache. App installation and destructive-reinstall confirmations remain interactive. First release supports one install target per invocation.

## Mobile SQLite

In `janus devices --mobile`, SQLite rows mirror the phone's `CONNECTED` and `READY` values by saved `mobileId`. Both show `-` (JSON `null`) if the phone is missing from the list. These flags describe the phone. Opening the database still requires app access.

Starting with Janus 0.2.12, run `janus spawn sqlite` to select a phone, app and database. Janus selects the database automatically if only one is available. You can also supply `MOBILE_ID --app PACKAGE --database ID --mode auto|live|snapshot --readonly`.

In `Select application`, type `/janus` to filter package names and bundle IDs as you type. Matching is case-insensitive. Move with ↑/↓, press Enter to choose the highlighted app, edit with Backspace, or press Esc to restore the original list.

The default `.mode table` draws a MySQL-style grid. Results wider than the terminal switch to one record at a time, with each field on its own line. Use `SELECT * FROM plan LIMIT 5\G` to request this layout for one query, `.mode vertical` to keep it, or `.mode json` for structured output.

Use `.columns plan` to compare fields, types, defaults and primary key positions. Use `.schema plan` to read formatted CREATE statements and `.indexes plan` to inspect index origins. JSON mode preserves the original SQL and PRAGMA values.

Auto prefers the [Flutter debug bridge](flutter/janus_sqlite_bridge/README.md), then a verified Android arm64 helper under the selected debug app, then a consistent app export. Live mode never imports a snapshot. Confirmation is required for temporary helper deployment and local copies. Type `.help` for the command list. Use `.tables`, `.schema products`, `SELECT * FROM products LIMIT 5;`, `.refresh` and `.quit`. Sessions begin read-only. Only an explicitly compatible Android native connection can request DML through a separate macOS prompt.

Use `janus connect SQLITE_ID` to reopen, `janus profile SQLITE_ID --json` to inspect cached schema offline, and `janus disconnect SQLITE_ID` to revoke sessions. `janus remove SQLITE_ID` forgets the local record and preserves the app's database. The managed Agent interface has no SQLite execution route.
