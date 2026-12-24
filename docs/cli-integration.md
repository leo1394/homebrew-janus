[English](cli-integration.md) | [简体中文](cli-integration-ZH.md)

# Integrating Agent CLIs with Janus

Janus handles native approval, Keychain access and IAM sign-in. An integrated CLI inspects the identity over a restricted session. Passwords and tokens stay with Janus. Check that the IAM service supports the protocol below before enrollment.

## 1. Register an account

```sh
janus credential --add iam --iam-host iam.example.com --environment test --username USER --json
```

The user enters the password in the Janus dialog or in a private foreground terminal with `--input tty`. Automation must never supply a password. Use the successful response's `resourceID` for subsequent session requests, or read the account `id` from `janus credential --json`. Treat IDs as opaque identifiers. The current format is `janusacc-xxxx-xxxx-xxxx-xxxxxxxxxxxx`; do not generate IDs or derive them from usernames. Existing clients should rediscover current IDs rather than retain an older ID format.

Replace `iam.example.com` with a hostname without a scheme, port or path. Janus uses HTTPS on port 443 and refuses redirects. Native approval binds the host, header namespace, environment and user. Session requests select a saved resource ID and cannot override its destination.

The adapter calls `POST /api/v1/auth/login`, `GET /api/v1/auth/me` and `POST /api/v1/auth/logout`. It expects HTTP 200 with JSON containing `code: 0`, with login and identity results under `data`. Headers default to `X-IAM-Environment`, `X-IAM-User-ID` and `X-IAM-Tenant-ID`. Use `--iam-namespace example` at enrollment to change the middle component. Other authentication protocols require separate adapters.

Legacy passwords without a host binding cannot be reused. On `credential_rotation_required`, verify the saved host and run `janus credential --rotate ACCOUNT_ID` to revalidate the login. Successful rotation preserves the account ID and previous Keychain item. Keep passwords out of chat, arguments, environment variables, logs and configuration.

## 2. Start the authorization process

Use a process API to launch Janus from a trusted installation path, without composing a shell command:

```text
janus session serve --idle-timeout 15m
```

Keep the child process and its stdin/stdout pipes open. The protocol uses UTF-8 with one JSON object per line. Reserve stdout for protocol messages and handle stderr separately from operation results. Send requests sequentially and wait for a response with the matching `requestID`. Input frames are limited to approximately 64 KiB. Do not send passwords, tokens or extra parameters.

This protocol is neither A2X nor JSON-RPC 2.0. Field names are case-sensitive and must match the examples below. `janus bridge` serves desktop sessions with remote Agents; it is not the CLI account authorization endpoint.

## 3. Request, use and close a session

Request authorization:

```json
{"version":1,"requestID":"1","method":"session.request","parameters":{"resourceID":"ACCOUNT_ID"}}
```

Janus displays native system authentication. On success:

```json
{"version":1,"requestID":"1","response":{"sessionID":"SESSION_ID","state":"active"}}
```

Request identity information over the same pipe:

```json
{"version":1,"requestID":"2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"inspect","subset":"identity"}}
```

`response.result` contains `authenticated`, `environment`, `system` and an allowlisted `principal` with `id`, `tenantID`, `username` and `displayName`. It contains no tokens.

List sessions belonging to the current pipe:

```json
{"version":1,"requestID":"3","method":"session.list","parameters":{}}
```

Explicitly sign out:

```json
{"version":1,"requestID":"4","method":"session.revoke","parameters":{"sessionID":"SESSION_ID"}}
```

Success returns `response.revoked=true`, then the process exits. Wait for the response before closing the pipe. Do not send a batch through a one-shot pipe and immediately signal EOF: EOF cancels authorization. Each process supports one account authorization; another process cannot reuse it by copying the session ID.

Users can also manage sessions with `janus session list`, `janus session close SESSION_ID` and `janus session revoke SESSION_ID`.

## 4. Lifecycle and error handling

- The idle timeout defaults to 15 minutes and accepts `5m` through `1h`. Successful operations reset the timer; list/status polling does not.
- EOF, explicit revocation, account removal/replacement and idle expiry end authorization. Remote token expiry requires fresh authorization; tokens are not automatically refreshed.
- Handle `response.error`: `approval_denied` means native approval was not completed; `resource_unavailable` means the resource is unavailable; `unsupported_operation` means the operation or parameters are unsupported. Sign-in or runtime failures may instead produce EOF or process exit, so checking JSON errors alone is insufficient.
- Stop the current flow when the user cancels. After expiry, request authorization again when the user needs an operation; do not repeatedly open dialogs or silently bypass Janus.
- Local closure acknowledgment does not confirm remote logout. Remote logout is best-effort.
- A session ID is not a bearer token. Fully privileged processes running under the same UID are outside the isolation guarantee; do not claim protection against every malicious local process.

## 5. Add another CLI/provider

The current endpoint allows IAM identity inspection only. It does not forward arbitrary URLs, HTTP headers or business requests. To add a provider:

1. Register provider metadata and constraints in `internal/store/accounts.go`. Keep deployment names and hosts out of shared code, documentation and diagrams.
2. Implement sign-in, identity verification, token lifecycle and sign-out in `internal/cliprovider/`. Keep tokens in Janus and return only allowlisted fields.
3. Integrate account enrollment, recovery and the appropriate display name/icon in `pkg/cli/credentials.go` and the native helper. Preserve signing, parent-process verification and Keychain policies.
4. Define an explicit operation allowlist and parameter/result schemas for `session.execute`. Business APIs require deliberate implementation, not returning a token to the CLI.
5. Test initial enrollment/cancellation, failed-password rollback, connection reuse, revocation, EOF, idle expiry, successful-operation timer reset and invalidation after credential deletion. Users complete native authorization for real-resource acceptance.

Implementation entry points: `pkg/cli/mysql.go` registers `session serve`; `internal/cliprovider/session.go` defines the stdio protocol; `internal/cliprovider/client.go` implements the current provider.

## 6. MySQL SQL authorization

MySQL and PostgreSQL use one device per engine, login, host and port. Read `instance.databases` in `janus profile DEVICE_ID --json` for cached observations. The interactive database selected by `-d` or `USE` is local to that session. Set the managed scope independently.

`session serve` routes the first request by saved resource ID: CLI account ID or MySQL/PostgreSQL **device ID**. Keep the same stdin connection open and correlate replies. MySQL reads reuse an existing connected Janus MySQL owner. Writes/changes require a database-scoped native approval.

### Reads: included in the current connected session

First connect the saved MySQL device with `janus connect DEVICE`. While that reusable connection is active, omit `scope` (or use `access: "read"`) to attach to its default `sql.query` + `sql.inspect` access. `session.request` selects/attaches the device; it does not show another native approval prompt or read a password. The response reports `readAccess: "all-accessible-databases"`. MySQL account privileges still apply. `scope.database`, when supplied, is only the default database for unqualified table names, not an authorization boundary. Use `database.table` to read another database without another approval.

```json
{"version":1,"requestID":"read-1","method":"session.request","parameters":{"resourceID":"MYSQL_DEVICE_ID","taskDescription":"Read the requested task records"}}
{"version":1,"requestID":"read-2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.query","sql":"SELECT * FROM example.tasks WHERE parent_id = ? ORDER BY image_url","args":["PARENT_ID"],"maxRows":1000,"timeoutMs":60000}}
```

`sql.inspect` with no default database lists accessible table metadata across databases; with a default database it lists that database's tables, or columns when `table` is supplied. The initial MySQL connection prompt discloses all-accessible-database Agent reads. Accounts with write privileges can still receive a read-only lease: query grammar, server read-only transactions and BASE TABLE checks enforce this lease's restriction. The server enforces its own account privileges.

The restricted read grammar supports single-table SELECT, WHERE, GROUP BY, HAVING, ORDER BY, LIMIT and COUNT/SUM/AVG/MIN/MAX/COALESCE/LOWER/UPPER/LENGTH/ROUND/ABS. FROM accepts `database.table`; values use placeholders and identifiers are simple ASCII names. Quoted literals/identifiers, JOINs, subqueries, CTEs, views, routines, arbitrary functions, variables, locking reads, comments and multiple statements remain unsupported. Unsupported SQL is not rewritten or retried.

### Writes/changes: one native approval per database

Open a separate `session serve` process and request `scope: {"access":"write","database":"example"}`. One native approval permits all supported INSERT/UPDATE/DELETE/ALTER operations in that database, plus existing reads. There is no per-statement-type approval. Read access cannot upgrade itself; write access requires a database. Legacy explicit write-operation scopes normalize to the same two-tier model and the native prompt describes the complete write/change scope. MySQL privileges are not elevated.

```json
{"version":1,"requestID":"write-1","method":"session.request","parameters":{"resourceID":"MYSQL_DEVICE_ID","scope":{"access":"write","database":"example"},"taskDescription":"Update the approved task status"}}
{"version":1,"requestID":"write-2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.update","sql":"UPDATE tasks SET status = ? WHERE id = ?","args":["done","TASK_ID"],"timeoutMs":10000}}
```

Supported write forms: `INSERT INTO table (columns) VALUES (?, ...)`, `UPDATE table SET column = ?, ... WHERE condition`, and `DELETE FROM table WHERE condition`. Operations are `sql.insert`, `sql.update`, `sql.delete`. Table names must be unqualified and execute only in the approved database; UPDATE/DELETE require WHERE. Only InnoDB base tables are accepted. Cross-database target names, multi-statement batches, routines and bulk INSERT forms are not exposed. Normal server triggers and constraints may have server-defined effects; database administrators and schema definitions are trusted.

Each successful write commits once and returns `affectedRows`. Failed statements roll back; there are no automatic retries. A failed COMMIT or unconfirmed rollback returns `write_outcome_unknown_do_not_retry`; a lost connection after submission also requires checking the outcome before retrying. Revocation cannot undo a committed operation.

### Schema changes

Use the already-approved write session's same `SESSION_ID`; **do not request another ALTER approval**. The initial write prompt warns about implicit commits and lack of rollback guarantees.

```json
{"version":1,"requestID":"ddl-1","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.alter","sql":"ALTER TABLE tasks ADD COLUMN note VARCHAR(100) NULL","timeoutMs":60000}}
```

This implementation supports one ADD/MODIFY/DROP/RENAME COLUMN or ADD [UNIQUE]/DROP INDEX action per ALTER statement, on an unqualified base table in the approved database. Common numeric/text/date types are supported; defaults, generated expressions, foreign keys, engine changes, table moves and multiple actions are rejected. CREATE/DROP TABLE, TRUNCATE and other DDL are not yet exposed. DDL executes once without a transaction wrapper. Failure returns `ddl_outcome_unknown_do_not_retry`; inspect schema state before any manual retry. Cancellation cannot guarantee rollback.

### Lifetime and limits

Input frames are bounded to approximately 64 KiB, SQL to 32 KiB. Reads return at most 1000 rows / 1 MiB / 1024 columns; operation timeout defaults to 10 seconds and is capped at 60 seconds. Results contain columns/types/rows/rowCount/truncated; non-null values are strings. Oversized/interrupted read results are discarded. Fixed error codes exclude raw server diagnostics.

Revoke with `session.revoke` on the same connection or `janus session revoke ID`. EOF, idle expiry, owner disconnection and device/account binding changes end inherited access. Read child sessions cannot call the unrestricted interactive query endpoint or use IDs from other connections. Monitoring does not renew idle time. Closing a stdio child does not disconnect the underlying owner or other interactive sessions. Revoke is accepted while busy; concurrent execution is rejected. Successful operations renew idle time. Session IDs alone confer no authority. If no connected owner is available, `mysql_connection_required` provides a connect command; there is no implicit authentication fallback. Older owners return `mysql_owner_upgrade_required` with reconnect guidance, without silently replacing running connections. Automated tests are separate from real native approval and database acceptance.

## 7. PostgreSQL

Connect the target database with `janus connect DEVICE_ID -d app`. On one `janus session serve` pipe, request a lease and use the returned sessionID in subsequent requests. `adapter` is `postgresql` and `readAccess` is `current-database`. Databases share a device ID. Set `scope.database` to a connected database. It may be omitted when only one is connected. Schema defaults to `public`. An unavailable owner returns `postgresql_connection_required`. No password is requested.

```jsonl
{"version":1,"requestID":"pg1","method":"session.request","parameters":{"resourceID":"DEVICE_ID","scope":{"access":"read","database":"app","schema":"public"}}}
{"version":1,"requestID":"pg2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.inspect","table":"orders"}}
{"version":1,"requestID":"pg3","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.query","sql":"SELECT id FROM orders WHERE id = $1 LIMIT 1","args":[42]}}
{"version":1,"requestID":"pg4","method":"session.revoke","parameters":{"sessionID":"SESSION_ID"}}
```

`sql.inspect` lists base tables or the columns of a named table. `sql.query` accepts `SELECT 1` or a column list, `*` or `count(*)` on one ordinary base table with built-in types. Use simple identifiers, optional comparison against `$1`, one ORDER BY column and LIMIT. The service reconstructs SQL, pins the search path and runs a read-only transaction. System schemas, cross-scope references, views, arbitrary functions, multiple statements, writes and DDL are denied. Limit results to 1,000 rows and 1 MiB. Timeout defaults to 10 seconds, maximum 60. Revoke, disconnect, credential changes, connection closure or idle expiry end access. Switching databases in the terminal never transfers a lease.
