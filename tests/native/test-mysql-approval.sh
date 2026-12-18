#!/bin/bash
# Exercise the production prompt builders without requesting authentication.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
{
    echo 'import Foundation'
    echo 'var useChinese = true'
    sed -n '/^func localized(/p' "$ROOT/native/main.swift"
    sed -n '/^private func mysqlDeviceName(/,/^private func confirmMySQLTransport(/{ /^private func confirmMySQLTransport(/!p; }' "$ROOT/native/DatabaseCredential.swift"
    cat <<'SWIFT'
let binding = "reader@db.example:3306"
let name = mysqlDeviceName(["provider": "mysql", "deviceName": "test_db"])
precondition(mysqlDeviceName(["provider": "mysql", "deviceName": "test\ndb"]) == nil)
precondition(mysqlDeviceName(["provider": "website", "deviceName": "test_db"]) == nil)
let read = mysqlApprovalReason(binding, name, database: "", access: "", idle: "")
precondition(read == "连接 MySQL 设备“test_db”\n当前连接默认允许本机 Agent 读取该 MySQL 账户可访问的所有库表")
precondition(mysqlApprovalReason(binding, nil, database: "", access: "", idle: "").contains(binding))
for chinese in [true, false] {
    useChinese = chinese
    let pgName = mysqlDeviceName(["provider": "postgresql", "deviceName": "pg_demo"])
    let pg = postgresApprovalReason(binding, pgName)
    precondition(pg.contains("PostgreSQL") && pg.contains("pg_demo") && !pg.contains(binding))
    precondition(pg.contains(chinese ? "当前数据库" : "this database"))
    precondition(postgresApprovalReason(binding, nil).contains(binding))
    let write = mysqlApprovalReason(binding, name, database: "reports", access: "write", idle: "15")
    let scoped = mysqlApprovalReason(binding, name, database: "reports", access: "read", idle: "15")
    for reason in [write, scoped] {
        precondition(reason.components(separatedBy: "\n").count == 2)
        precondition(reason.contains("test_db") && reason.contains("reports") && reason.contains("15"))
        precondition(!reason.contains(binding) && !reason.contains("TLS"))
    }
    precondition(write.contains(chinese ? "增删改" : "DELETE") && write.contains(chinese ? "表结构" : "ALTER TABLE"))
    precondition(scoped.contains(chinese ? "仅可读取" : "Read-only"))
}
print("PASS: PostgreSQL and MySQL connection and scoped approval prompts")
SWIFT
} | swift -module-cache-path "$ROOT/build/module-cache" -
