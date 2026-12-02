# Janus browser extension (development)

Export the extension with `janus browser export ./janus-browser-extension`, or load this source directory as an unpacked extension in Chrome or Edge. Copy its extension ID, then register the matching signed local Janus build:

```sh
./build/bin/janus browser install --browser chrome --extension-id YOUR_EXTENSION_ID
./build/bin/janus credential --add website --domain example.com --username alice
```

Use `--browser edge` for Edge. No Web Store ID is assumed. Registration requires no password. Account passwords are entered only in the native Janus window.

Open the HTTP or HTTPS login page and click the extension. It requests active-tab permission, matches the exact origin, and asks for native approval before filling. It never automatically submits. First release supports one top-level, same-origin POST form with one visible password field and an unambiguous username field. SSO business-system relationships are not modeled. Accounts match the exact scheme and domain and username, retaining explicit port boundaries; subdomains never share credentials. `--url` preserves the HTTP(S) entry path (such as `/backend`) and discards query and fragment. `--connect` opens that saved entry URL; `--domain` defaults to an HTTPS root. HTTP is labeled unencrypted in the extension and native approval; HTTPS accounts and permits cannot be reused on HTTP. Cross-origin frames and website-specific success/logout adapters are not included.

`janus session list|close|revoke` includes website operation authorizations. Revocation does not log out the website. Native Messaging disconnect revokes the connection's grants. Browser passwords and cookies are not exposed through the Agent CLI.

Account edits/recovery stage a separate credential; old credentials remain selected. Candidate promotion requires explicit native confirmation and is marked user-confirmed, not automatically verified. Secrets are never stored in extension storage; the intended website can read filled fields. Native UI/OS compromise is outside this boundary.

Unregister using `janus browser uninstall chrome` (or edge). This preserves account metadata and Keychain credentials. This source extension is not yet a signed store release. Actual browser/native integration must be accepted locally before production distribution.

Native website reads verify the signed Chrome/Edge parent process, as well as the signed Janus helper caller. Other Chromium variants are not enabled. The private host connection still does not isolate a compromised browser or arbitrary same-user malware.

Register with `--idle-timeout 5m` through `1h` (default `15m`). Each fill permit lasts 30 seconds and can be consumed once. A completed fill receipt can survive navigation on the same website for explicit user confirmation; it cannot deliver a password again. Pending fills are canceled on navigation. Confirmation is available only on the original origin.

Audit files under the registry's `website/audit` directory contain event names and opaque IDs, never usernames, URLs, passwords or permits. Each host audit file is capped at 8 MiB; if it fills, archive it and reconnect. Removing an account deletes its selected credential and current staged candidate; older recovery items remain preserved. A partial Keychain deletion failure retains the account record for retry.

For development acceptance, use `JANUS_DEV_DATA_DIR="$HOME/.janus-website-accept"` with the signed development CLI for all commands, including registration. The generated launcher retains this isolation. Do not point older stable versions at a registry containing website accounts.
