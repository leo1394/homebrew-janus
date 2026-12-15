---
name: janus-confidential
description: Use Janus Confidential CLI when inspecting cached device information or agent capabilities, connecting to a saved SSH or MySQL device, resolving a device nickname, or using an approved Janus provider session.
---

For device information or capabilities, run `janus profile <ID-or-name> --json` first. This reads local observations and their timestamps offline. If the requested information is missing, report the gap; use `--refresh` only when current information is requested.

Run `janus skill guide` for the workflow matching the installed Janus version.
Resolve the intended device before connecting. Keep password entry and approvals in the native Janus UI.
