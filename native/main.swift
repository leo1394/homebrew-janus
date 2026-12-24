import AppKit
import Security
import LocalAuthentication
import Darwin

@_silgen_name("proc_pidpath")
func janus_proc_pidpath(_ pid: Int32, _ buffer: UnsafeMutableRawPointer, _ size: UInt32) -> Int32

func fail(_ message: String) -> Never { fputs("janus-keychain: " + message + "\n", stderr); exit(1) }
let started = Double(ProcessInfo.processInfo.environment["JANUS_TRACE_EPOCH"] ?? "") ?? Date().timeIntervalSince1970
func trace(_ phase: String) {
    if ProcessInfo.processInfo.environment["JANUS_TRACE"] == "1" {
        fputs(String(format: "janus-keychain phase=%@ elapsed_ms=%.0f\n", phase, (Date().timeIntervalSince1970-started)*1000), stderr)
    }
}
if CommandLine.arguments == [CommandLine.arguments[0], "selector-input-source"] { runSelectorInputSource() }
trace("helper_entered")
trace("helper_revision_identity_v5")
// Keep Janus prompts consistent with the CLI until it offers a language setting.
let useChinese = false
func localized(_ english: String, _ chinese: String) -> String { useChinese ? chinese : english }
func loginKeychain() throws -> SecKeychain {
    trace("keychain_open_start")
    defer { trace("keychain_open_complete") }
    var keychain: SecKeychain?
    try checked(SecKeychainOpen(NSHomeDirectory()+"/Library/Keychains/login.keychain-db", &keychain))
    guard let keychain else { throw NSError(domain: "Janus", code: 1) }
    return keychain
}
// A terminal request must never trigger an implicit Keychain unlock dialog.
func credentialKeychain(input: String, parent: pid_t, allowUnlock: @autoclosure () -> Bool) throws -> SecKeychain {
    if input != "gui" { try setKeychainInteraction(false) }
    let keychain = try loginKeychain()
    do {
        try ensureLoginKeychainUnlocked(input: input, terminal: CredentialTerminal(parent: parent, timeout: 60), allowUnlock: allowUnlock, isUnlocked: {
            var status = SecKeychainStatus()
            try checked(SecKeychainGetStatus(keychain, &status))
            return status & kSecUnlockStateStatus != 0
        }, unlock: { request in
            switch request {
            case .dialog: return SecKeychainUnlock(keychain, 0, nil, false)
            case .withoutPassword: return SecKeychainUnlock(keychain, 0, nil, true)
            case .password(let bytes): return SecKeychainUnlock(keychain, UInt32(bytes.count), bytes.baseAddress, true)
            }
        })
    } catch let error as LoginKeychainError {
        func report(_ code: String, _ message: String, status: OSStatus? = nil) -> Never {
            if CommandLine.arguments.last == "--database-credential" {
                let suffix = status.map { " \($0)" } ?? ""
                fputs("JANUS_CREDENTIAL_ERROR \(code)\(suffix)\n", stderr)
            }
            let detail = status.map { " (macOS status \($0))" } ?? ""
            fail("\(message)\(detail) [\(code.uppercased())]")
        }
        switch error {
        case .locked: report("keychain_locked", "login Keychain is locked. Unlock it on the Mac before retrying.")
        case .cancelled: report("keychain_unlock_cancelled", "login Keychain unlock cancelled")
        case .timeout: report("keychain_unlock_timeout", "login Keychain unlock timed out")
        case .invalid: report("keychain_unlock_failed", "invalid terminal input for login Keychain")
        case .failed(let status):
            switch status {
            case errSecInteractionNotAllowed, errSecInteractionRequired:
                report("keychain_interaction_required", "macOS requires interaction to unlock the login Keychain. Unlock it on the Mac.", status: status)
            case errSecAuthFailed:
                report("keychain_auth_denied", "macOS denied login Keychain authentication. Verify the login Keychain password on the Mac.", status: status)
            default:
                report("keychain_unlock_failed", "macOS could not unlock the login Keychain", status: status)
            }
        }
    }
    return keychain
}

func credentialInputFailure(_ error: CredentialInputError) -> Never {
    func report(_ code: String, _ message: String) -> Never {
        if CommandLine.arguments.last == "--database-credential" { fputs("JANUS_CREDENTIAL_ERROR \(code)\n", stderr) }
        fail("\(message) [\(code.uppercased())]")
    }
    switch error {
    case .mismatch: report("password_mismatch", "passwords did not match; nothing saved")
    case .timeout: report("input_timeout", "terminal input timed out; nothing saved")
    case .unavailable: report("input_unavailable", "credential entry requires a private foreground terminal or --input gui on a desktop")
    case .invalid: report("invalid_input", "invalid or oversized terminal input")
    case .cancelled: report("input_cancelled", "terminal input cancelled")
    }
}
func item(_ keychain: SecKeychain, _ service: String, _ user: String) throws -> SecKeychainItem? {
    trace("keychain_find_start")
    defer { trace("keychain_find_complete") }
    return try withoutKeychainUI {
        var result: CFTypeRef?
        let query = credentialReferenceQuery(keychain, service, user)
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        try checked(status)
        guard let result, CFGetTypeID(result) == SecKeychainItemGetTypeID() else { throw NSError(domain: "Janus", code: 2) }
        return (result as! SecKeychainItem)
    }
}
func authorize(_ reason: String, parent: pid_t) -> Bool {
    ownerVerificationFailure(reason, parent: parent) == nil
}
func ownerVerificationFailure(_ reason: String, parent: pid_t) -> ApprovalPolicy.PolicyError? {
    trace("authentication_context_start")
    let context = LAContext()
    context.touchIDAuthenticationAllowableReuseDuration = 0
    defer { context.invalidate() }
    var error: NSError?
    trace("authentication_policy_start")
    guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else { return .unavailable }
    trace("authentication_policy_complete")
    let lock = NSLock()
    var result: Bool?
    var failure: ApprovalPolicy.PolicyError = .denied
    trace("authentication_submitted") // System API has no window-shown callback.
    context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { allowed, error in
        lock.lock(); defer { lock.unlock() }
        result = allowed
        if let error = error as? LAError {
            switch error.code {
            case .userCancel, .appCancel, .systemCancel: failure = .cancelled
            case .notInteractive, .invalidContext: failure = .unavailable
            default: break
            }
        }
    }
    let deadline = Date(timeIntervalSinceNow: 180)
    while Date() < deadline && getppid() == parent {
        lock.lock(); let answer = result, rejected = failure; lock.unlock()
        if let answer { trace("authentication_completed"); return answer ? nil : rejected }
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.02))
    }
    return getppid() == parent ? .timeout : .cancelled
}
#if JANUS_IDENTITY_MIGRATOR
runIdentityMigration()
#endif
#if JANUS_APPROVAL_TEST
try DualApprovalTests.main()
exit(0)
#endif
let args = CommandLine.arguments
if args.count == 2 && args[1] == "--exclusive-recovery" {
    do {
        let team = try migrationTeam(currentHelperIdentifier)
        _ = try checkedMigrationParent(getppid(), team, expectedIdentifier: "com.janus.ai.confidential.cli")
        var pipe = stat()
        guard fstat(STDOUT_FILENO, &pipe) == 0, pipe.st_mode & S_IFMT == S_IFIFO else { fail("private output required") }
        let data = FileHandle.standardInput.readDataToEndOfFile()
        guard data.count <= 32768, let q = try JSONSerialization.jsonObject(with: data) as? [String:String],
              let account = q["account"], account.count == 64, account.allSatisfy({ $0.isHexDigit }),
              let token = q["token"], token.utf8.count <= 4096 else { fail("invalid recovery request") }
        let service = "com.janus.ai.exclusive-recovery.v1"
        let keychain = try loginKeychain()
        let existing = try item(keychain, service, account)
        if token.isEmpty {
            if let existing { FileHandle.standardOutput.write(try readSavedPassword(existing)) }
        } else {
            let secret = Data(token.utf8)
            if let existing {
                try secret.withUnsafeBytes { bytes in
                    try checked(SecKeychainItemModifyAttributesAndData(existing, nil, UInt32(bytes.count), bytes.baseAddress))
                }
            } else {
                let attributes: [String:Any] = [kSecClass as String:kSecClassGenericPassword, kSecAttrService as String:service,
                    kSecAttrAccount as String:account, kSecAttrAccess as String:try makeAccess(),
                    kSecUseKeychain as String:keychain, kSecValueData as String:secret]
                try checked(SecItemAdd(attributes as CFDictionary,nil))
            }
        }
        exit(0)
    } catch { fail("exclusive recovery Keychain operation failed") }
}
if args.count == 2 && args[1] == "--approval-policy" { ApprovalPolicy.command() }
if args.count == 2 && args[1] == "--database-credential" { runDatabaseCredential() }
if args.count == 2 && args[1] == "--agenux-mfa" { runAgenuxMFA(terminal: false) }
if args.count == 2 && args[1] == "--agenux-mfa-tty" { runAgenuxMFA(terminal: true) }
if args.count == 2 && args[1] == "--build-info" {
    print("janus-keychain identity-v5")
    exit(0)
}
if args.count == 2 && args[1] == "--self-test" {
    do { guard policyIsProtected(try makeAccess()) else { fail("unprotected ACL") }; print("ACL policy OK"); exit(0) }
    catch { fail("ACL policy inspection failed") }
}
// OpenSSH is the immediate parent. Only trust a display name when the
// process that started it is the signed Janus CLI from this team.
func sshStartedByJanus(_ sshPID: pid_t) -> Bool {
    var info = proc_bsdinfo()
    let size = Int32(MemoryLayout<proc_bsdinfo>.size)
    guard proc_pidinfo(sshPID, PROC_PIDTBSDINFO, 0, &info, size) == size, info.pbi_ppid > 1,
          let team = try? migrationTeam(currentHelperIdentifier),
          let requirement = try? migrationRequirement("com.janus.ai.confidential.cli", team) else { return false }
    var code: SecCode?
    guard SecCodeCopyGuestWithAttributes(nil, [kSecGuestAttributePid as String: NSNumber(value: info.pbi_ppid)] as CFDictionary, [], &code) == errSecSuccess,
          let code else { return false }
    return SecCodeCheckValidity(code, SecCSFlags(rawValue: kSecCSStrictValidate), requirement) == errSecSuccess && getppid() == sshPID
}

func sshDeviceLabel(_ environment: [String: String], trusted: Bool) -> String? {
    guard trusted, let name = environment["JANUS_SSH_DEVICE_NAME"], name.utf8.count <= 800,
          !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
          name.rangeOfCharacter(from: CharacterSet.controlCharacters.union(.newlines)) == nil else { return nil }
    switch environment["JANUS_SSH_DEVICE_KIND"] {
    case "ssh": return localized("SSH device “\(name)”", "SSH 设备“\(name)”")
    case "agent": return localized("Agent device “\(name)”", "Agent 设备“\(name)”")
    default: return nil
    }
}

func sshApprovalReason(_ label: String?, binding: String, needsMigration: Bool) -> String {
    if needsMigration {
        return localized("update SSH credential access and connect to \(label ?? binding)", "更新 SSH 凭据访问权限并连接 \(label ?? binding)")
    }
    if let label { return localized("connect to \(label)", "连接 \(label)") }
    return localized("Use saved SSH password for \(binding)", "使用已保存的 SSH 密码连接 \(binding)")
}

let deleting = args.count == 5 && args[1] == "--delete"
let diagnosing = args.count == 5 && args[1] == "--diagnose-access"
let env = ProcessInfo.processInfo.environment
let host = (deleting || diagnosing) ? args[2] : env["JANUS_SSH_HOST"] ?? ""
let user = (deleting || diagnosing) ? args[3] : env["JANUS_SSH_USER"] ?? ""
let portText = (deleting || diagnosing) ? args[4] : env["JANUS_SSH_PORT"] ?? ""
guard host.range(of: "^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$", options: .regularExpression) != nil,
      user.range(of: "^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$", options: .regularExpression) != nil,
      let port = Int(portText), (1...65535).contains(port) else { fail("invalid SSH context") }
let credentialNamespace = env["JANUS_SSH_NAMESPACE"] ?? ""
guard credentialNamespace.isEmpty || credentialNamespace.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { fail("invalid credential namespace") }
let recoverySlot = env["JANUS_SSH_RECOVERY_SLOT"] ?? ""
guard recoverySlot.isEmpty || recoverySlot.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { fail("invalid recovery slot") }
let namespacePrefix = (credentialNamespace.isEmpty ? "" : "development:" + credentialNamespace + ":") + (recoverySlot.isEmpty ? "" : "recovery:" + recoverySlot + ":")
let credentialSuffix = namespacePrefix + host.lowercased() + ":" + String(port)
let legacyService = "app.janus.ssh.password.v1:" + credentialSuffix
let previousService = previousCredentialPrefix + credentialSuffix
let service = currentCredentialPrefix + credentialSuffix
func selectedItem(_ keychain: SecKeychain) throws -> SecKeychainItem? {
    if let current = try item(keychain, service, user) { return current }
    return try item(keychain, previousService, user) ?? item(keychain, legacyService, user)
}
if diagnosing {
    do {
        let keychain = try loginKeychain()
        var status = SecKeychainStatus()
        try checked(SecKeychainGetStatus(keychain, &status))
        var report: [String: Any] = ["unlocked": status & kSecUnlockStateStatus != 0, "credentialRead": false]
        report["currentIdentityItem"] = try item(keychain, service, user) != nil
        report["previousIdentityItem"] = try item(keychain, previousService, user) != nil
        if let value = try selectedItem(keychain) {
            report["exists"] = true
            var access: SecAccess?
            try checked(SecKeychainItemCopyAccess(value, &access))
            guard let access else { fail("access metadata unavailable") }
            report["applicationCurrent"] = policyIsProtected(access)
            report["partitionCurrent"] = try partitionIsCurrent(access, helperPartition())
            let rule = try passwordPartitionACL(access)
            var apps: CFArray?, description: CFString?
            var selector = SecKeychainPromptSelector(rawValue: 0)
            try checked(SecACLCopyContents(rule, &apps, &description, &selector))
            if let description {
                report["partitionKinds"] = try passwordPartitionValues(description as String).map { String($0.prefix(while: { $0 != ":" })) }
            }
        } else { report["exists"] = false }
        let data = try JSONSerialization.data(withJSONObject: report, options: [.sortedKeys])
        FileHandle.standardOutput.write(data); print(""); exit(0)
    } catch { let e = error as NSError; fail("metadata diagnostic domain=\(e.domain) code=\(e.code)") }
}
if deleting {
    do { let keychain = try loginKeychain(); for key in [service, previousService, legacyService] { if let value = try item(keychain, key, user) { try checked(SecKeychainItemDelete(value)) } }; exit(0) }
    catch { fail("could not delete Keychain item") }
}
// A failed first login must not leave a wrong password at the live service.
// Only the signed CLI can finish this one random, endpoint-bound candidate.
let inputMode = env["JANUS_SSH_INPUT"] ?? "gui"
let trial = env["JANUS_SSH_TRIAL"] ?? ""
guard trial.isEmpty || trial.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { fail("invalid enrollment request") }
let trialService = currentCredentialPrefix + "trial:" + trial + ":" + credentialSuffix
if args.count == 2 && ["--commit-ssh", "--discard-ssh"].contains(args[1]) {
    do {
        let caller = getppid()
        _ = try checkedMigrationParent(caller, migrationTeam(currentHelperIdentifier), expectedIdentifier: "com.janus.ai.confidential.cli")
        guard inputMode == "tty", !trial.isEmpty else { fail("invalid enrollment request") }
        let keychain = try credentialKeychain(input: "unavailable", parent: caller, allowUnlock: false)
        guard let candidate = try item(keychain, trialService, user) else { exit(0) }
        guard getppid() == caller else { exit(1) }
        if args[1] == "--discard-ssh" {
            try checked(SecKeychainItemDelete(candidate))
        } else {
            // Rename the item in place, retaining its ACL. Duplicate service
            // names fail instead of replacing another concurrent enrollment.
            try service.withCString { name in
                // kSecServiceItemAttr ('svce') is not imported into Swift.
                var attr = SecKeychainAttribute(tag: 0x73766365, length: UInt32(service.utf8.count), data: UnsafeMutableRawPointer(mutating: name))
                try withUnsafeMutablePointer(to: &attr) { pointer in
                    var attrs = SecKeychainAttributeList(count: 1, attr: pointer)
                    try checked(SecKeychainItemModifyAttributesAndData(candidate, &attrs, 0, nil))
                }
            }
        }
        exit(0)
    } catch { fail("could not finalize SSH Keychain enrollment") }
}
guard args.count == 2 else { fail("missing SSH prompt") }
let parent = getppid()
var parentPath = [CChar](repeating: 0, count: 4096)
let count = parentPath.withUnsafeMutableBytes { janus_proc_pidpath(parent, $0.baseAddress!, UInt32($0.count)) }
guard count > 0, String(cString: parentPath) == "/usr/bin/ssh" else { fail("credential consumer must be system SSH") }
var output = stat()
guard fstat(STDOUT_FILENO, &output) == 0, output.st_mode & S_IFMT == S_IFIFO else { fail("credential output must be an SSH pipe") }
let terminalInput = inputMode == "tty"
if terminalInput {
    guard !trial.isEmpty, sshStartedByJanus(parent) else { fail("terminal entry requires signed Janus") }
} else if inputMode == "gui" {
    trace("application_init_start")
    let app = NSApplication.shared
    installDialogEditingMenu()
    app.setActivationPolicy(.accessory)
    trace("application_init_complete")
}
let prompt = args[1]
let deviceLabel = sshDeviceLabel(env, trusted: env["JANUS_SSH_DEVICE_NAME"] != nil && sshStartedByJanus(parent))
let sshBinding = "\(user)@\(host):\(port)"
let sshDetails = (deviceLabel.map { $0 + "\n" } ?? "") + sshBinding
func alert(_ title: String, _ detail: String) -> NSAlert {
    let dialog = NSAlert()
    dialog.icon = NSWorkspace.shared.icon(forFile: "/System/Applications/Utilities/Terminal.app")
    dialog.messageText = title
    dialog.informativeText = detail
    dialog.window.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
    NSApplication.shared.activate(ignoringOtherApps: true)
    dialog.addButton(withTitle: localized("Connect", "连接"))
    dialog.addButton(withTitle: localized("Cancel", "取消"))
    return dialog
}
// OpenSSH asks for host-key consent before any password request.
if prompt.contains("Are you sure you want to continue connecting") {
    if terminalInput {
        guard prompt.contains("fingerprint"), prompt.contains("SHA256:") else { fail("missing SHA256 host key fingerprint") }
        do {
            _ = try CredentialTerminal(parent: parent).choice(sshDetails + localized("\nVerify the SSH fingerprint independently.\n", "\n请通过可信渠道核对 SSH 主机指纹。\n") + prompt, allowed: ["yes"])
            guard sshStartedByJanus(parent) else { exit(1) }
            print("yes"); exit(0)
        } catch let error as CredentialInputError { credentialInputFailure(error) }
        catch { exit(1) }
    }
    guard inputMode == "gui" else { credentialInputFailure(.unavailable) }
    let dialog = alert(localized("Trust SSH host key?", "信任此 SSH 主机密钥？"), (deviceLabel.map { $0 + "\n" } ?? "") + prompt)
    trace("hostkey_dialog_presenting")
    guard dialog.runModal() == .alertFirstButtonReturn, getppid() == parent else { exit(1) }
    print("yes"); exit(0)
}
guard prompt.lowercased().contains("password:") else { fail("unsupported SSH challenge; only password authentication is supported") }
var credentialStage = "keychain_lookup"
do {
    trace("keychain_lookup")
    let keychain = try credentialKeychain(input: inputMode, parent: parent, allowUnlock: sshStartedByJanus(parent))
    if credentialNamespace.isEmpty && recoverySlot.isEmpty, try item(keychain, service, user) == nil, try item(keychain, previousService, user) != nil {
        credentialStage = "identity_migration"
        try migratePreviousIdentity(host: host, user: user, port: port)
        guard getppid() == parent else { throw NSError(domain: "Janus", code: 3) }
    }
    let ownItem = try item(keychain, service, user)
    let savedItem = try ownItem ?? item(keychain, legacyService, user)
    if let value = savedItem {
      do {
        trace("saved_credential_found")
        credentialStage = "acl_check"
        trace("acl_copy_start")
        var access: SecAccess?
        try checked(SecKeychainItemCopyAccess(value, &access))
        guard let access else { fail("saved credential access policy unavailable") }
        trace("acl_copy_complete")
        trace("acl_policy_start")
        let applicationCurrent = policyIsProtected(access)
        trace(applicationCurrent ? "application_current" : "application_migration_required")
        trace("partition_check_start")
        credentialStage = "partition_check"
        let expectedPartition = try helperPartition()
        let partitionCurrent = try partitionIsCurrent(access, expectedPartition)
        trace(partitionCurrent ? "partition_current" : "partition_migration_required")
        if ownItem == nil && (!applicationCurrent || !partitionCurrent) {
            credentialStage = "legacy_credential_incompatible"
            throw NSError(domain: NSOSStatusErrorDomain, code: Int(errSecNoAccessForItem))
        }
        let needsMigration = !applicationCurrent || !partitionCurrent
        trace("acl_policy_complete")
        let reason = sshApprovalReason(deviceLabel, binding: sshBinding, needsMigration: needsMigration)
        credentialStage = "owner_authorization"
        var secret = try authorizedSecret(authorize: {
            if let id = env["JANUS_SSH_DEVICE_ID"] {
                guard deviceLabel != nil, let name = env["JANUS_SSH_DEVICE_NAME"], let kind = env["JANUS_SSH_DEVICE_KIND"] else { return false }
                return DualApproval.authorizeConnection(reason, user + "@" + host.lowercased() + ":" + String(port), parent,
                                                        id: id, name: name, kind: kind, namespace: credentialNamespace, migration: needsMigration)
            }
            return authorize(reason, parent: parent)
        }, read: {
            guard getppid() == parent else { throw NSError(domain: "Janus", code: 3) }
            if needsMigration {
                credentialStage = "acl_migration"
                trace("acl_migration_start")
                try updateHelperAccess(access)
                credentialStage = "partition_migration"
                try updatePartitionAccess(access, expectedPartition)
                trace("acl_commit_start")
                credentialStage = "acl_commit"
                try commitVerifiedAccess(commit: {
                    SecKeychainItemSetAccess(value, access)
                }, verify: {
                    var observed: SecAccess?
                    guard SecKeychainItemCopyAccess(value, &observed) == errSecSuccess,
                          let observed else { trace("acl_readback_unavailable"); return false }
                    let applicationMatches = policyIsProtected(observed)
                    let partitionMatches = (try? partitionIsCurrent(observed, expectedPartition)) == true
                    trace(applicationMatches ? "acl_readback_application_current" : "acl_readback_application_mismatch")
                    trace(partitionMatches ? "acl_readback_partition_current" : "acl_readback_partition_mismatch")
                    let current = applicationMatches && partitionMatches
                    trace(current ? "acl_readback_current" : "acl_readback_incomplete")
                    return current
                }, reauthorize: {
                    credentialStage = "acl_recovery_authorization"
                    trace("acl_recovery_authorization_required")
                    return authorize(localized("macOS reported an error after updating SSH access. Verify again to retry reading the saved password.", "macOS 更新 SSH 访问权限后报告错误。请再次验证身份，以重试读取已保存的密码。"), parent: parent)
                })
                guard getppid() == parent else { throw NSError(domain: "Janus", code: 3) }
                trace("acl_commit_complete")
                trace("credential_helper_migrated")
            }
            credentialStage = "credential_read"
            trace("credential_read_start")
            let data = try readSavedPassword(value)
            trace("credential_read_complete")
            return data
        })
        defer { secret.resetBytes(in: 0..<secret.count) }
        guard getppid() == parent, !secret.contains(10), !secret.contains(13), !secret.contains(0) else { fail("invalid or expired credential") }
        trace("credential_delivery_start")
        FileHandle.standardOutput.write(secret)
        FileHandle.standardOutput.write(Data([10])); trace("credential_delivery_complete"); exit(0)
      } catch {
        let failure = error as NSError
        guard canEnrollSeparateCredential(hasOwnItem: ownItem != nil, stage: credentialStage, domain: failure.domain, code: failure.code),
              getppid() == parent else { throw error }
        guard inputMode == "gui" else { fail("legacy credential requires explicit recovery with janus rotate") }
        trace("legacy_credential_recovery_required")
        let recovery = alert(localized("Janus Confidential CLI - Saved credential unavailable", "Janus Confidential CLI - 旧凭据无法使用"),
            localized("macOS denied access to the old credential. Re-enter the SSH password to save a separate Janus Confidential CLI credential. The old password will not be overwritten or deleted.", "macOS 拒绝访问旧凭据。可重新输入 SSH 密码，保存为独立的 Janus Confidential CLI 凭据。旧密码将保留，不会删除或覆盖。"))
        recovery.buttons[0].title = localized("Enter SSH password", "重新输入 SSH 密码")
        guard recovery.runModal() == .alertFirstButtonReturn, getppid() == parent else { throw error }
      }
    }
    trace("saved_credential_absent")
    var secret: Data
    if terminalInput {
        secret = try CredentialTerminal(parent: parent).password("SSH · " + sshDetails + localized("\nVerify the SSH login before selecting the new Keychain item.", "\nSSH 登录验证成功后才会启用新的钥匙串凭据。"))
        guard sshStartedByJanus(parent) else { exit(1) }
    } else {
        guard inputMode == "gui" else { credentialInputFailure(.unavailable) }
        let dialog = alert(localized("Janus Confidential CLI - Save confidentially", "Janus Confidential CLI - 安全保存"), sshDetails + "\n" + localized("Password saved in macOS Keychain.", "密码仅保存到 macOS 钥匙串。"))
        if !recoverySlot.isEmpty {
            dialog.messageText = localized("Janus Confidential CLI - Recover SSH credential", "Janus Confidential CLI - 恢复 SSH 凭据")
            dialog.informativeText = sshDetails + "\n" + localized("Save a separate credential. The old item is retained. Janus switches only after SSH authentication succeeds.", "保存独立凭据，保留旧条目。仅在 SSH 认证成功后切换。")
        }
        dialog.window.title = dialog.messageText
        let saveButton = dialog.buttons[0]
        saveButton.title = localized("Save", "保存")
        saveButton.keyEquivalent = "\r"
        saveButton.bezelColor = .systemBlue
        saveButton.contentTintColor = .white
        dialog.window.defaultButtonCell = saveButton.cell as? NSButtonCell
        let field = NSSecureTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 24))
        field.placeholderString = localized("Enter password", "密码")
        dialog.accessoryView = field
        dialog.window.initialFirstResponder = field
        trace("password_dialog_presenting")
        // Our own window is observable; the authentication system window is not.
        let observer = NotificationCenter.default.addObserver(forName: NSWindow.didBecomeKeyNotification, object: dialog.window, queue: .main) { _ in if dialog.window.isVisible { trace("password_dialog_visible") } }
        defer { NotificationCenter.default.removeObserver(observer) }
        let deadline = Date(timeIntervalSinceNow: 180)
        let timer = Timer(timeInterval: 0.1, repeats: true) { _ in
            if getppid() != parent || Date() > deadline { field.stringValue = ""; NSApp.abortModal(); dialog.window.orderOut(nil) }
        }
        RunLoop.main.add(timer, forMode: .modalPanel)
        defer { timer.invalidate() }
        guard dialog.runModal() == .alertFirstButtonReturn, getppid() == parent else { field.stringValue = ""; exit(1) }
        secret = Data(field.stringValue.utf8)
        field.stringValue = ""
    }
    defer { secret.resetBytes(in: 0..<secret.count) }
    guard !secret.isEmpty, secret.count <= 16384, !secret.contains(0), !secret.contains(10), !secret.contains(13) else { fail("invalid password") }
    credentialStage = "credential_save"
    let attributes: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: terminalInput ? trialService : service, kSecAttrAccount as String: user,
        kSecAttrLabel as String: label, kSecValueData as String: secret,
        kSecAttrAccess as String: try makeAccess(), kSecUseKeychain as String: keychain]
    trace("credential_save_start")
    try checked(SecItemAdd(attributes as CFDictionary, nil))
    trace("credential_save_complete")
    trace("credential_delivery_start")
        FileHandle.standardOutput.write(secret)
    FileHandle.standardOutput.write(Data([10]))
} catch let error as CredentialInputError { credentialInputFailure(error) }
catch {
    let failure = error as NSError
    let detail: String
    if failure.domain == NSOSStatusErrorDomain {
        detail = (SecCopyErrorMessageString(OSStatus(failure.code), nil) as String?) ?? "Security operation failed"
    } else { detail = "Operation denied or invalid result" }
    fail("stage=\(credentialStage) domain=\(failure.domain) code=\(failure.code): \(detail). No password was delivered; any completed ACL migration remains applied.")
}

// One-time codes never enter Keychain, environment variables, files or logs.
func runAgenuxMFA(terminal: Bool) -> Never {
    do {
        let parent = getppid()
        let team = try migrationTeam(currentHelperIdentifier)
        _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
        var output = stat()
        guard fstat(STDOUT_FILENO, &output) == 0, output.st_mode & S_IFMT == S_IFIFO else { exit(1) }
        let context = ProcessInfo.processInfo.environment
        let target = context["JANUS_MFA_TARGET"] ?? ""
        let kind = context["JANUS_MFA_TYPE"] ?? ""
        let instance = context["JANUS_MFA_INSTANCE"] ?? ""
        let identifier = "^[a-z][a-z0-9-]{0,31}$"
        guard target.utf8.count <= 1024, !target.isEmpty,
              target.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value < 127 }),
              kind.isEmpty || kind.range(of: identifier, options: .regularExpression) != nil,
              instance.isEmpty || instance.range(of: identifier, options: .regularExpression) != nil else { exit(1) }
        let chinese = useChinese
        if terminal {
            let name = agentDisplayName(kind, chinese: chinese)
            let agent = instance.isEmpty || instance == "default" ? name : "\(name) (\(instance))"
            do {
                var code = try CredentialTerminal(parent: parent).agentCode("\(agent)\n\(target)")
                defer { code.resetBytes(in: 0..<code.count) }
                _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
                FileHandle.standardOutput.write(code)
            } catch CredentialInputError.cancelled { exit(2) }
            catch CredentialInputError.invalid { exit(3) }
            catch CredentialInputError.timeout { exit(4) }
            exit(0)
        }
        let app = NSApplication.shared
        installDialogEditingMenu()
        app.setActivationPolicy(.accessory)
        let (dialog, field) = makeAgentVerificationDialog(target: target, kind: kind, chinese: chinese, instance: instance)
        dialog.window.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        let deadline = Date(timeIntervalSinceNow: 180)
        let timer = Timer(timeInterval: 0.1, repeats: true) { _ in
            if getppid() != parent || Date() > deadline { field.clear(); NSApp.abortModal(); dialog.window.orderOut(nil) }
        }
        RunLoop.main.add(timer, forMode: .common)
        app.activate(ignoringOtherApps: true)
        let answer = dialog.runModal()
        timer.invalidate()
        guard answer == .alertFirstButtonReturn, getppid() == parent else { field.clear(); exit(2) }
        _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
        var code = Data(field.code.utf8)
        field.clear()
        guard code.count == 6, code.allSatisfy({ $0 >= 48 && $0 <= 57 }) else { code.resetBytes(in: 0..<code.count); exit(1) }
        FileHandle.standardOutput.write(code)
        code.resetBytes(in: 0..<code.count)
        exit(0)
    } catch { fail("MFA prompt unavailable; no code delivered") }
}
