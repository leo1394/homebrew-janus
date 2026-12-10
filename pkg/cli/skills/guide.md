# Janus Confidential CLI

For SSH and MySQL connections, use the Janus device adapter. Resolve a device nickname from the task context and public metadata in `janus devices --json`. Match type, name and environment. Use the unique device ID. If several targets fit, ask which one the user means before connecting.

Use `janus connect DEVICE_ID` for an interactive SSH or MySQL session. The user enters credentials only in the native UI. Never request credentials in chat or extract them from Keychain.

For programmatic MySQL access, first establish the saved device's reusable Janus connection. Start `janus session serve` and keep its stdin/stdout open. Send one JSON object per line with version 1, a fresh requestID, method and parameters. Use session.request with the device resourceID and a specific taskDescription. Wait for an active session before calling session.execute with its sessionID. For a read, use sql.query with parameterized SQL. For an authorized write, request scope.access "write" and scope.database for the target database and wait for native approval.

For saved CLI provider access, select the account resourceID from `janus credential --json`, then request the provider session through the same session service. Use only the operations authorized for that resource. Correlate replies by requestID. Revoke the session or close the pipe on completion. Stop on denial, expiry or revocation.
