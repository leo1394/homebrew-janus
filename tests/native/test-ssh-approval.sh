#!/bin/bash
# Check the actual localized SSH prompt builders without using credentials.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
{
    echo 'import Foundation'
    echo 'var useChinese = true'
    sed -n '/^func localized(/p' "$ROOT/native/main.swift"
    sed -n '/^func sshDeviceLabel(/,/^let deleting =/{ /^let deleting =/!p; }' "$ROOT/native/main.swift"
    cat <<'SWIFT'
let binding = "alice@example.invalid:22"
for (kind, title) in [("ssh", "SSH"), ("agent", "Agent")] {
    let env = ["JANUS_SSH_DEVICE_KIND": kind, "JANUS_SSH_DEVICE_NAME": "测试 · Build"]
    precondition(sshDeviceLabel(env, trusted: false) == nil)
    for chinese in [true, false] {
        useChinese = chinese
        let label = sshDeviceLabel(env, trusted: true)
        let reason = sshApprovalReason(label, binding: binding, needsMigration: false)
        precondition(reason == (chinese ? "连接 \(title) 设备“测试 · Build”" : "connect to \(title) device “测试 · Build”"))
        let migration = sshApprovalReason(label, binding: binding, needsMigration: true)
        precondition(migration.contains("测试 · Build") && migration.contains(chinese ? "更新" : "update"))
    }
}
for name in ["", " ", "bad\nname", "bad\u{2028}name", String(repeating: "a", count: 801)] {
    precondition(sshDeviceLabel(["JANUS_SSH_DEVICE_KIND":"ssh", "JANUS_SSH_DEVICE_NAME":name], trusted: true) == nil)
}
precondition(sshDeviceLabel(["JANUS_SSH_DEVICE_KIND":"other", "JANUS_SSH_DEVICE_NAME":"Build"], trusted: true) == nil)
precondition(sshApprovalReason(nil, binding: binding, needsMigration: false).contains(binding))
print("PASS: SSH and Agent authorization prompts")
SWIFT
} | swift -module-cache-path "$ROOT/build/module-cache" -
