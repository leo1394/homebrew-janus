import AppKit
import Foundation
import Security
import Darwin

// Display only. Keychain lookup and storage always use the original binding.
private func mysqlDeviceName(_ request: [String: String]) -> String? {
    guard ["mysql", "postgresql"].contains(request["provider"] ?? ""), let name = request["deviceName"],
          !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, name.utf8.count <= 800,
          name.rangeOfCharacter(from: CharacterSet.controlCharacters.union(.newlines)) == nil else { return nil }
    return name
}

// macOS supplies the application name and the authentication instructions.
private func mysqlApprovalReason(_ binding: String, _ deviceName: String?, database: String, access: String, idle: String) -> String {
    let target = deviceName.map { localized("MySQL device “\($0)”", "MySQL 设备“\($0)”") } ?? "MySQL (\(binding))"
    if access == "write" {
        return localized("allow the local Agent to modify \(target)\nINSERT, UPDATE, DELETE and ALTER TABLE in “\(database)” only. Expires after \(idle) idle minutes",
                         "授权本机 Agent 修改 \(target)\n仅限“\(database)”库的数据增删改和表结构变更，闲置 \(idle) 分钟后过期")
    }
    if !database.isEmpty && database != "*" {
        return localized("allow the local Agent to read from \(target)\nRead-only access to “\(database)”. Expires after \(idle) idle minutes",
                         "授权本机 Agent 读取 \(target)\n仅可读取“\(database)”库，闲置 \(idle) 分钟后过期")
    }
    return localized("connect to \(target)\nBy default, the local Agent can read all databases and tables accessible to this MySQL account",
                     "连接 \(target)\n当前连接默认允许本机 Agent 读取该 MySQL 账户可访问的所有库表")
}

private func postgresApprovalReason(_ binding: String, _ deviceName: String?) -> String {
    let target = deviceName.map { localized("PostgreSQL device “\($0)”", "PostgreSQL 设备“\($0)”") } ?? "PostgreSQL (\(binding))"
    return localized("connect to \(target)\nThe local Agent can read permitted tables in this database",
                     "连接 \(target)\n本机 Agent 可读取当前数据库中获准访问的表")
}

private func confirmMySQLTransport(_ request: [String: String], _ binding: String, _ parent: pid_t, _ team: String) throws -> Never {
    let fingerprint = request["fingerprint"] ?? ""
    let previous = request["previousFingerprint"] ?? ""
    for value in [fingerprint, previous] where !value.isEmpty {
        guard value.utf8.count == 64, value.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { fail("invalid certificate fingerprint") }
    }
    guard previous.isEmpty || !fingerprint.isEmpty && previous != fingerprint else { fail("invalid transport change") }
    let plain = fingerprint.isEmpty
    let engine = request["provider"] == "postgresql" ? "PostgreSQL" : "MySQL"
    let title = plain ? localized("\(engine) encryption unavailable", "\(engine) 连接无法加密") :
        (previous.isEmpty ? localized("Cannot verify \(engine) server identity", "无法验证 \(engine) 服务器身份") : localized("\(engine) server certificate changed", "\(engine) 服务器证书已更换"))
    // Trust changes still require the actual server address.
    var details = (mysqlDeviceName(request).map { $0 + "\n" } ?? "") + binding + "\n\n"
    if plain {
        details += localized("The server did not advertise TLS. An unencrypted connection can expose credentials and data. Cancel unless you have verified the network and server.", "服务器未声明支持 TLS。未加密连接可能暴露凭据和数据。请先确认网络和服务器可信，否则请取消。")
    } else {
        details += localized("The connection will be encrypted. Verify this certificate fingerprint with the server administrator before trusting it.", "连接仍会加密。请先与服务器管理员核对证书指纹，再决定是否信任。")
        details += "\n\nSHA-256\n" + fingerprint.uppercased()
        if !previous.isEmpty { details += localized("\n\nPrevious SHA-256\n", "\n\n原 SHA-256\n") + previous.uppercased() }
    }
    details += localized("\n\nOnce applies to this connection and its shared sessions. Remember saves this choice for this device after a successful login.", "\n\n仅本次适用于当前连接及其共享会话。选择记住后，登录成功才会为此设备保存该设置。")
    if request["input"] == "tty" {
        let choice = try CredentialTerminal(parent: parent).choice(title + "\n" + details, allowed: ["once", "remember"])
        _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
        FileHandle.standardOutput.write(Data(choice.utf8))
        exit(0)
    }
    _ = NSApplication.shared
    NSApp.setActivationPolicy(.accessory)
    let dialog = NSAlert()
    dialog.alertStyle = .warning
    dialog.messageText = title
    dialog.informativeText = details
    dialog.addButton(withTitle: localized("Cancel", "取消"))
    dialog.addButton(withTitle: plain ? localized("Connect Once", "仅本次允许明文") : localized("Trust Once", "仅本次信任"))
    dialog.addButton(withTitle: plain ? localized("Allow and Remember", "允许明文并记住") : localized("Trust and Remember", "信任并记住"))
    dialog.buttons[0].keyEquivalent = "\r"
    NSApp.activate(ignoringOtherApps: true)
    let timer = Timer(timeInterval: 0.25, repeats: true) { _ in
        if getppid() != parent { NSApp.abortModal();dialog.window.orderOut(nil) }
    }
    RunLoop.main.add(timer, forMode: .modalPanel)
    let choice = dialog.runModal()
    timer.invalidate()
    guard choice == .alertSecondButtonReturn || choice == .alertThirdButtonReturn else { exit(2) }
    _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
    FileHandle.standardOutput.write(Data((choice == .alertSecondButtonReturn ? "once" : "remember").utf8))
    exit(0)
}

// Separate entry point: the existing OpenSSH-only consumer check is unchanged.
// Only the signed Janus owner process receives data through its private pipe.
func runDatabaseCredential() -> Never {
    var phase = "caller_validation"
    do {
        let parent = getppid()
        let team = try migrationTeam(currentHelperIdentifier)
        _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
        phase = "request_validation"
        var output = stat()
        guard fstat(STDOUT_FILENO, &output) == 0, output.st_mode & S_IFMT == S_IFIFO else { fail("database credential output requires a private pipe") }
        let data = FileHandle.standardInput.readData(ofLength: 8193)
        guard data.count <= 8192,
              let request = try JSONSerialization.jsonObject(with: data) as? [String: String],
              Set(request.keys).isSubset(of: ["input", "accountId", "host", "user", "port", "operation", "namespace", "tlsMode", "provider", "environment", "iamNamespace", "legacyIAMDelete", "websiteOrigin", "browser", "candidateAccountId", "sqlDatabase", "sqlTask", "sqlIdleMinutes", "sqlAccess", "fingerprint", "previousFingerprint", "deviceName", "deviceID", "targetDatabase"]),
              let account = request["accountId"], account.range(of: "^account:[a-f0-9]{32}$", options: .regularExpression) != nil,
              let host = request["host"], host.range(of: "^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$", options: .regularExpression) != nil,
              let user = request["user"], !user.isEmpty, user.utf8.count <= 254, user.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }),
              let port = request["port"], let number = Int(port), (1...65535).contains(number),
              let operation = request["operation"], ["read", "enroll", "delete", "confirm", "transport"].contains(operation) else { fail("invalid database credential request") }
        let provider = request["provider"] ?? "mysql"
        let environment = request["environment"] ?? ""
        let isCLI = provider == "iam"
        let isPostgres = provider == "postgresql"
        let targetDatabase = isPostgres ? request["targetDatabase"] ?? "" : ""
        guard targetDatabase.utf8.count <= 63, targetDatabase.rangeOfCharacter(from: CharacterSet.controlCharacters.union(.newlines)) == nil else { fail("invalid database name") }
        let databaseSuffix = targetDatabase.isEmpty ? "" : "/" + targetDatabase
        let iamNamespace = request["iamNamespace"] ?? ""
        if isCLI {
            let labels = host.split(separator: ".", omittingEmptySubsequences: false)
            guard number == 443, labels.count > 1,
                  labels.allSatisfy({ $0.range(of: #"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\z"#, options: .regularExpression) != nil }),
                  environment.range(of: #"^[A-Za-z0-9][A-Za-z0-9_-]{0,31}\z"#, options: .regularExpression) != nil,
                  iamNamespace.range(of: #"^[a-z][a-z0-9-]{0,31}\z"#, options: .regularExpression) != nil,
                  (request["tlsMode"] ?? "verify") == "verify" else { fail("invalid IAM binding") }
        } else {
            guard (provider == "website" || provider == "mysql" || isPostgres) && environment.isEmpty && iamNamespace.isEmpty else { fail("invalid provider binding") }
        }
        let isWebsite = provider == "website"
        if !isWebsite && user.range(of: "^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$", options: .regularExpression) == nil { fail("invalid account username") }
        let websiteOrigin = request["websiteOrigin"] ?? ""
        let browser = request["browser"] ?? ""
        if isWebsite {
            guard let url = URLComponents(string: websiteOrigin), ["http", "https"].contains(url.scheme ?? ""), url.host?.lowercased() == host.lowercased(), (url.port ?? (url.scheme == "http" ? 80 : 443)) == number, url.user == nil, url.password == nil, url.query == nil, url.fragment == nil, url.path.isEmpty, ["", "Chrome", "Edge"].contains(browser) else { fail("invalid website origin binding") }
        }
        if isWebsite && operation == "read" { try checkedWebsiteBrowser(parent, browser) }
        let kind = isWebsite ? localized("Website", "网站") : (isCLI ? "CLI IAM" : isPostgres ? "PostgreSQL" : "MySQL")
        let tlsMode = request["tlsMode"] ?? "verify"
        guard ["verify", "disabled"].contains(tlsMode) || ((provider == "mysql" || isPostgres) && ["auto", "pinned"].contains(tlsMode)) else { fail("invalid TLS mode") }
        let input = request["input"] ?? "gui"
        guard ["gui", "tty", "unavailable"].contains(input), !isWebsite || input == "gui" else { fail("invalid credential input") }
        if input == "unavailable" && (operation == "transport" || operation == "enroll") { credentialInputFailure(.unavailable) }
        if operation == "transport" {
            guard provider == "mysql" || isPostgres, tlsMode == "auto", request["fingerprint"] != nil, request["previousFingerprint"] != nil else { fail("invalid transport request") }
            try confirmMySQLTransport(request, user + "@" + host.lowercased() + ":" + port + databaseSuffix, parent, team)
        }
        let transportNotice = tlsMode == "disabled" ? localized("\nTLS disabled: this connection is not encrypted.", "\nTLS 已禁用：此连接未加密。") :
            (tlsMode == "pinned" ? localized("\nTLS uses the saved server certificate fingerprint.", "\nTLS 使用已保存的服务器证书指纹。") : "")
        let sqlDatabase = request["sqlDatabase"] ?? ""
        let sqlTask = request["sqlTask"] ?? ""
        let sqlIdle = request["sqlIdleMinutes"] ?? ""
        let sqlAccess = request["sqlAccess"] ?? ""
        guard ["", "read", "write"].contains(sqlAccess) else { fail("invalid SQL access") }
        if !sqlDatabase.isEmpty {
            guard provider == "mysql", operation == "read", (sqlDatabase == "*" && (sqlAccess == "" || sqlAccess == "read") || sqlDatabase.range(of: "^[A-Za-z_][A-Za-z0-9_]{0,63}$", options: .regularExpression) != nil), sqlTask.utf8.count <= 512, sqlTask.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }), let minutes = Int(sqlIdle), (5...60).contains(minutes) else { fail("invalid SQL authorization scope") }
        } else if !sqlTask.isEmpty || !sqlIdle.isEmpty || !sqlAccess.isEmpty { fail("missing SQL authorization scope") }
        let namespace = request["namespace"] ?? ""
        guard namespace.isEmpty || namespace.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { fail("invalid database namespace") }
        let service = (isWebsite ? "app.janus.confidential.cli.website.password.v1:" : isCLI ? "app.janus.confidential.cli.cliprovider.password.v1:" : isPostgres ? "app.janus.confidential.cli.postgresql.password.v1:" : "app.janus.confidential.cli.mysql.password.v1:") + (namespace.isEmpty ? "" : "development:" + namespace + ":") + account
        let binding = isWebsite ? websiteOrigin + " · " + user : (isCLI ? "https://\(host) · \(iamNamespace) · \(environment) · \(user)" : user + "@" + host.lowercased() + ":" + port)
        let deviceName = mysqlDeviceName(request)
        let websiteTransportNotice = isWebsite && websiteOrigin.hasPrefix("http://") ? localized("\nHTTP: this website connection is not encrypted.", "\nHTTP：此网站连接未加密。") : ""
        let websiteNotice = isWebsite ? localized("\nBrowser: \(browser.isEmpty ? "Janus" : browser)\nAction: fill this website only. Website login is not yet verified.", "\n浏览器：\(browser.isEmpty ? "Janus" : browser)\n操作：仅填写此网站。尚未验证网站登录。") : ""
        phase = "keychain_open"
        // Scoped sessions and background operations must never solicit a Keychain password.
        let directConnection = operation == "read" && (provider == "mysql" || isPostgres) && sqlDatabase.isEmpty && sqlAccess.isEmpty
        let interactive = (operation == "enroll" && !isWebsite) || directConnection
        let keychain = try input == "gui" && !interactive ? loginKeychain() : credentialKeychain(input: input, parent: parent, allowUnlock: interactive)
        if input == "gui" {
            _ = NSApplication.shared
            installDialogEditingMenu()
            NSApp.setActivationPolicy(.accessory)
        }
        if operation == "confirm" {
            guard isWebsite, authorize(localized("Confirm you successfully signed in to \(websiteOrigin) as \(user). Select the tested credential; retain the previous item.", "确认你已以 \(user) 成功登录 \(websiteOrigin)。选用测试过的凭据，并保留旧条目。"), parent: parent) else { exit(2) }
            phase = "caller_validation"
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            exit(0)
        }
        let candidateAccount = request["candidateAccountId"] ?? ""
        guard candidateAccount.isEmpty || (isWebsite && operation == "delete" && candidateAccount != account && candidateAccount.range(of: "^account:[a-f0-9]{32}$", options: .regularExpression) != nil) else { fail("invalid candidate credential") }
        phase = "item_lookup"
        // Only explicit deletion may look up a pre-host-binding item.
        let legacyDelete = request["legacyIAMDelete"] == "1"
        guard !legacyDelete || (isCLI && operation == "delete") else { fail("invalid legacy credential operation") }
        let saved = try item(keychain, service, legacyDelete ? environment + ":" + user : binding)
        if operation == "delete" {
            phase = "authorization"
            guard authorize(localized("Delete the \(kind) credential for \(binding)", "删除 \(binding) 的 \(kind) 凭据"), parent: parent) else { exit(2) }
            phase = "caller_validation"
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            phase = "item_delete"
            if !candidateAccount.isEmpty {
                let candidateService = String(service.dropLast(account.count)) + candidateAccount
                if let candidate = try item(keychain, candidateService, binding) { try checked(SecKeychainItemDelete(candidate)) }
            }
            if let saved { try checked(SecKeychainItemDelete(saved)) }
            exit(0)
        }
        var secret = Data()
        defer { secret.resetBytes(in: 0..<secret.count) }
        if let saved {
            guard operation == "read" else { fail("database credential already exists") }
            var access: SecAccess?
            try checked(SecKeychainItemCopyAccess(saved, &access))
            guard let access, policyIsProtected(access), try partitionIsCurrent(access, "teamid:" + team) else { fail("database credential access policy mismatch; explicit recovery required") }
            let reason = isPostgres ? postgresApprovalReason(binding + databaseSuffix, deviceName) : provider == "mysql"
                ? mysqlApprovalReason(binding, deviceName, database: sqlDatabase, access: sqlAccess, idle: sqlIdle)
                : localized("Connect to \(kind) as \(binding)", "以 \(binding) 连接 \(kind)") + transportNotice + websiteNotice + websiteTransportNotice
            secret = try authorizedSecret(authorize: {
                if (provider == "mysql" || isPostgres), sqlDatabase.isEmpty, sqlAccess.isEmpty,
                   let name = deviceName, let id = request["deviceID"] {
                    let transport = tlsMode == "disabled" ? "TLS disabled" : "TLS " + tlsMode
                    return DualApproval.authorizeConnection(reason + transportNotice, binding, parent, id: id, name: name,
                                                            kind: provider, namespace: namespace, database: targetDatabase, transport: transport)
                }
                return authorize(reason, parent: parent)
            }, read: {
                phase = "caller_validation"
                _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
                phase = "item_read"
                return try readSavedPassword(saved)
            })
        } else {
            guard operation == "enroll" else { fail("database credential is missing; explicit recovery required") }
            if input == "tty" {
                var details = kind + " · " + binding + databaseSuffix + transportNotice
                if isPostgres { details += localized("\nThe local Agent can read permitted tables in this database.", "\n本机 Agent 可读取当前数据库中获准访问的表。") }
                if provider == "mysql" { details += localized("\nThe local Agent can read all tables accessible to this account.", "\n本机 Agent 可读取该 MySQL 账户可访问的所有库表。") }
                details += localized("\nSave in macOS Keychain after login verification.", "\n登录验证成功后保存到 macOS 钥匙串。")
                secret = try CredentialTerminal(parent: parent).password(details)
            } else {
                let dialog = NSAlert()
                dialog.icon = isWebsite ? NSImage(systemSymbolName: "globe", accessibilityDescription: "Website") : isCLI ? NSWorkspace.shared.icon(forFile: "/System/Applications/Utilities/Terminal.app") : isPostgres ? NSImage(systemSymbolName: "cylinder", accessibilityDescription: "PostgreSQL") : NSImage(data: Data(base64Encoded: mysqlDialogIconData)!)
                dialog.messageText = localized("Janus Confidential CLI - Save confidentially", "Janus Confidential CLI - 安全保存")
                let targetText = isCLI ? "\(kind) · https://\(host)\n" + localized("Environment: \(environment) · Account: \(user)", "环境：\(environment) · 账号：\(user)") : "\(kind) · \(deviceName ?? binding)"
                dialog.informativeText = targetText + "\n\n" + (isCLI ? localized("The password is saved only in macOS Keychain. The account is registered after sign-in verification.", "密码仅保存在 macOS 钥匙串，登录验证成功后登记账户。") : localized("The password is saved only in macOS Keychain. The device is registered after connection verification.", "密码仅保存在 macOS 钥匙串，连接验证成功后登记设备。"))
                if isWebsite { dialog.informativeText = "\(websiteOrigin)\n\(user)\n\n" + localized("Save in macOS Keychain. Website login remains unverified; submit only on the approved website.", "保存到 macOS 钥匙串。网站登录尚未验证；请仅在批准的网站提交。") + websiteTransportNotice }
                if isPostgres { dialog.informativeText += localized("\nThe local Agent can read permitted tables in this database.", "\n本机 Agent 可读取当前数据库中获准访问的表。") }
                dialog.informativeText += transportNotice
                dialog.addButton(withTitle: localized("Save", "保存"));dialog.addButton(withTitle: localized("Cancel", "取消"))
                dialog.buttons[0].keyEquivalent = "\r";dialog.buttons[0].bezelColor = .systemBlue
                let field = NSSecureTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 24))
                field.placeholderString = localized("Enter password", "密码")
                dialog.accessoryView = field;dialog.window.initialFirstResponder = field
                NSApp.activate(ignoringOtherApps: true)
                let deadline = Date(timeIntervalSinceNow: 180)
                let timer = Timer(timeInterval: 0.1, repeats: true) { _ in
                    if getppid() != parent || Date() > deadline { field.stringValue = "";NSApp.abortModal();dialog.window.orderOut(nil) }
                }
                RunLoop.main.add(timer, forMode: .modalPanel);defer { timer.invalidate() }
                guard dialog.runModal() == .alertFirstButtonReturn, getppid() == parent else { field.stringValue = "";exit(2) }
                secret = Data(field.stringValue.utf8);field.stringValue = ""
            }
            guard !secret.isEmpty, secret.count <= 16384, !secret.contains(0) else { fail("invalid database password") }
            phase = "caller_validation"
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            if input == "tty" {
                // Only a one-byte verification result travels back from the
                // signed owner. EOF, denial and parent exit leave no item.
                var channel = stat()
                guard fstat(3, &channel) == 0, channel.st_mode & S_IFMT == S_IFIFO else { fail("missing verification channel") }
                FileHandle.standardOutput.write(secret)
                FileHandle.standardOutput.closeFile()
                var result: UInt8 = 0
                guard Darwin.read(3, &result, 1) == 1, result == 1 else { secret.resetBytes(in: 0..<secret.count); exit(2) }
                _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            }
            let attributes: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: service, kSecAttrAccount as String: binding,
                kSecAttrLabel as String: "Janus \(kind) password", kSecValueData as String: secret,
                kSecAttrAccess as String: try makeAccess(), kSecUseKeychain as String: keychain]
            phase = "item_save"
            try checked(SecItemAdd(attributes as CFDictionary, nil))
            if input == "tty" { secret.resetBytes(in: 0..<secret.count); exit(0) }
        }
        _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
        if isWebsite && operation == "read" { try checkedWebsiteBrowser(parent, browser) }
        FileHandle.standardOutput.write(secret)
        exit(0)
    } catch let error as CredentialInputError { credentialInputFailure(error) }
    catch {
        let failure = error as NSError
        if failure.domain == "JanusAuthorization" { exit(2) }
        let status = failure.domain == NSOSStatusErrorDomain ? " " + String(failure.code) : ""
        fputs("JANUS_CREDENTIAL_ERROR " + phase + status + "\n", stderr)
        fail("database credential operation failed; no credential was returned")
    }
}

// Source: https://www.mysql.com/common/logos/logo-mysql-170x115.png
private let mysqlDialogIconData = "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"

// The extension ID is an allowlist, not proof of a browser process. Require
// the signed browser that launched the Janus host before releasing a password.
func checkedWebsiteBrowser(_ hostPID: pid_t, _ browser: String) throws {
    var info = kinfo_proc()
    var size = MemoryLayout<kinfo_proc>.stride
    var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, hostPID]
    guard sysctl(&mib, UInt32(mib.count), &info, &size, nil, 0) == 0, size > 0 else { throw NSError(domain: "JanusBrowser", code: 1) }
    var code: SecCode?
    try checked(SecCodeCopyGuestWithAttributes(nil, [kSecGuestAttributePid as String: NSNumber(value: info.kp_eproc.e_ppid)] as CFDictionary, [], &code))
    guard let code else { throw NSError(domain: "JanusBrowser", code: 3) }
    try checked(SecCodeCheckValidity(code, SecCSFlags(rawValue: kSecCSStrictValidate), websiteBrowserRequirement(browser)))
}

func websiteBrowserRequirement(_ browser: String) throws -> SecRequirement {
    let identifier: String
    let team: String
    switch browser {
    case "Chrome": identifier = "com.google.Chrome"; team = "EQHXZ8M8AV"
    case "Edge": identifier = "com.microsoft.edgemac"; team = "UBF8T346G9"
    default: throw NSError(domain: "JanusBrowser", code: 2)
    }
    let text = "anchor apple generic and identifier \"\(identifier)\" and certificate leaf[subject.OU] = \"\(team)\""
    var requirement: SecRequirement?
    try checked(SecRequirementCreateWithString(text as CFString, [], &requirement))
    guard let requirement else { throw NSError(domain: "JanusBrowser", code: 4) }
    return requirement
}
