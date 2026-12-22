---
name: janus-confidential
description: Use Janus Confidential CLI when inspecting cached device information or agent capabilities, connecting to a saved SSH, PostgreSQL or MySQL device, resolving a device nickname, or using an approved Janus provider session.
---

For device information or capabilities, run `janus profile <ID-or-name> --json` first. This reads local observations and their timestamps offline. If the requested information is missing, report the gap; use `--refresh` only when current information is requested.

MySQL and PostgreSQL identify each device by engine, login, host and port. Inspect cached `instance.databases` with `janus profile DEVICE_ID --json`. Interactive `janus connect DEVICE_ID -d DB` selects a database for that session only. Set managed scopes separately.

For PostgreSQL, the same login, host and port share one device ID across databases. Read the last observed CONNECT list at `sections["postgresql:databases"].data.databases` in `janus profile DEVICE_ID --json`. Check freshness and use `-d DB` to connect to a specific database. Use `janus profile DEVICE_ID --database DB --schema public --table TABLE --json` for cached metadata. Programmatic reads require an active owner and a read-only `janus session serve` lease for the connected database and one schema. Set `scope.database` explicitly when multiple databases are connected. Never use a direct driver or terminal as a fallback.

Run `janus skill guide` for the workflow matching the installed Janus version.
For Android, iOS or mobile SQLite, check `janus plugin info mobile-devices` locally. If the plugin is missing, report `janus plugin install mobile-devices` and wait for the user to request installation. Use `JANUS_NONINTERACTIVE=1` for automated mobile commands. Do not substitute an SSH connection.

Resolve the intended device before connecting. Keep password entry and approvals in the native Janus UI.
