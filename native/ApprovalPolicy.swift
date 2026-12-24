import CryptoKit
import Darwin
import Foundation
import OpenDirectory
import Security

struct ApprovalPolicy: Codable, Equatable {
    let mode: String
    let threshold: Int
    let approvers: [String]
    let hostPin: String
    let target: String
    let revision: String

    static let local = ApprovalPolicy(mode: "local", threshold: 0, approvers: [], hostPin: "", target: "", revision: "")
    static let directory = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/JanusApproval")
    private static let service = "com.janus.ai.confidential.connection-policy.v1"

    var valid: Bool {
        if mode == "local" { return self == Self.local }
        guard hostPin.count == 64, target.count == 64, UUID(uuidString: revision) != nil,
              Set(approvers).count == approvers.count, approvers.allSatisfy({ $0.count == 64 && $0.allSatisfy(\.isHexDigit) }) else { return false }
        if mode == "quorum" { return threshold >= 2 && threshold <= approvers.count && approvers.count <= 16 }
        return ["remote", "either", "both"].contains(mode) && threshold == 0 && approvers.count == 1
    }

    var summary: [String: Any] {
        ["mode": mode, "threshold": threshold, "approvers": approvers.map { String($0.prefix(16)) }]
    }

    static func account(_ id: String, _ namespace: String) -> String {
        DualApproval.digest(Data((namespace + "|" + id).utf8))
    }

    static func binding(_ kind: String, _ address: String) -> String {
        DualApproval.digest(Data((kind + "|" + address).utf8))
    }

    // Only a missing policy defaults to local. Corrupt or inaccessible records
    // never silently lower a device's requirements.
    static func load(_ account: String) throws -> ApprovalPolicy {
        let keychain = try loginKeychain()
        guard let saved = try item(keychain, service, account) else { return .local }
        let data = try withoutKeychainUI { () throws -> Data in
            var value: CFTypeRef?
            try checked(SecItemCopyMatching(savedPasswordQuery(saved, keychain: keychain) as CFDictionary, &value))
            guard let data = value as? Data, data.count < 8192 else { throw PolicyError.storage }
            return data
        }
        let result = try JSONDecoder().decode(Self.self, from: data)
        guard result.valid else { throw PolicyError.storage }
        return result
    }

    private func save(_ account: String) throws {
        guard valid else { throw PolicyError.invalid }
        let keychain = try loginKeychain()
        let data = try JSONEncoder().encode(self)
        if let saved = try item(keychain, Self.service, account) {
            try data.withUnsafeBytes { bytes in
                try checked(SecKeychainItemModifyAttributesAndData(saved, nil, UInt32(bytes.count), bytes.baseAddress))
            }
        } else {
            let attributes: [String:Any] = [kSecClass as String:kSecClassGenericPassword, kSecAttrService as String:Self.service,
                kSecAttrAccount as String:account, kSecAttrAccess as String:try makeAccess(),
                kSecUseKeychain as String:keychain, kSecValueData as String:data]
            try checked(SecItemAdd(attributes as CFDictionary,nil))
        }
    }

    enum PolicyError: String, Error { case invalid, insufficient, unpaired, declined, storage, partial, unavailable, cancelled, timeout, denied }

    private static func verifyTerminalOwner(_ reason: String, parent: pid_t) throws {
        let uid = getuid()
        guard uid != 0, geteuid() == uid, let entry = getpwuid(uid) else { throw PolicyError.unavailable }
        let name = String(cString: entry.pointee.pw_name)
        guard let node = ODNodeCreateWithNodeType(nil, nil, UInt32(kODNodeTypeLocalNodes), nil)?.takeRetainedValue(),
              let record = ODNodeCopyRecord(node, kODRecordTypeUsers, name as CFString, [kODAttributeTypeUniqueID] as CFArray, nil)?.takeRetainedValue(),
              let ids = ODRecordCopyValues(record, kODAttributeTypeUniqueID, nil)?.takeRetainedValue() as? [String],
              ids == [String(uid)] else { throw PolicyError.unavailable }
        let terminal = CredentialTerminal(parent: parent, timeout: 120)
        let allowed = try terminal.verifyOwner(reason, account: name) { bytes in
            guard let password = CFStringCreateWithBytesNoCopy(nil, bytes.bindMemory(to: UInt8.self).baseAddress,
                bytes.count, CFStringBuiltInEncodings.UTF8.rawValue, false, kCFAllocatorNull) else { return false }
            return ODRecordVerifyPassword(record, password, nil)
        }
        guard allowed else { throw PolicyError.denied }
    }

    struct Change {
        let id: String
        let key: String
        let old: ApprovalPolicy
        let next: ApprovalPolicy
    }

    // Keychain writes are per item. Check all revisions before the first write
    // and restore only our own writes if a later item fails.
    static func commit(_ changes: [Change], read: (String) throws -> ApprovalPolicy,
                       write: (String, ApprovalPolicy) throws -> Void) throws {
        for c in changes { guard try read(c.key) == c.old else { throw PolicyError.storage } }
        var attempted = [Change]()
        do {
            for c in changes where c.old != c.next {
                guard try read(c.key) == c.old else { throw PolicyError.storage }
                attempted.append(c)
                try write(c.key, c.next)
                guard try read(c.key) == c.next else { throw PolicyError.storage }
            }
        } catch {
            var restored = true
            for c in attempted.reversed() {
                do {
                    if try read(c.key) == c.next { try write(c.key, c.old) }
                    if try read(c.key) != c.old { restored = false }
                } catch { restored = false }
            }
            throw restored ? PolicyError.storage : PolicyError.partial
        }
    }

    struct Phone {
        let ip: String
        let data: Data
        var id: String { DualApproval.digest(data) }
        var label: String { ip + " · " + id.prefix(16) }
        func displayInfo(primaryIP: String) -> [String:Any] {
            ["fingerprint": id, "endpoint": ip, "primary": ip == primaryIP]
        }
    }

    struct Registry {
        let host: String
        let primaryIP: String
        let pin: String
        let phones: [Phone]

        init() throws {
            let dir = ApprovalPolicy.directory
            guard let config = try? Data(contentsOf: dir.appendingPathComponent("config.json")),
                  let object = try JSONSerialization.jsonObject(with: config) as? [String:String],
                  let host = object["Host"], let primary = object["PhoneIP"] else { throw PolicyError.unpaired }
            if primary == "gateway" {
                guard let node = try? Data(contentsOf: dir.appendingPathComponent("gateway.pub")), node.count == 32,
                      let data = try? Data(contentsOf: dir.appendingPathComponent("paired-phone")),
                      (try? P256.Signing.PublicKey(x963Representation: data)) != nil else { throw PolicyError.unpaired }
                self.host = host
                primaryIP = primary
                pin = DualApproval.digest(node)
                phones = [Phone(ip: primary, data: data)]
                return
            }
            guard let pem = try? String(contentsOf: dir.appendingPathComponent("server.crt"), encoding: .utf8),
                  let start = pem.range(of: "-----BEGIN CERTIFICATE-----"),
                  let end = pem.range(of: "-----END CERTIFICATE-----"), start.upperBound < end.lowerBound,
                  let cert = Data(base64Encoded: String(pem[start.upperBound..<end.lowerBound]), options: .ignoreUnknownCharacters),
                  SecCertificateCreateWithData(nil, cert as CFData) != nil else { throw PolicyError.unpaired }
            self.host = host
            primaryIP = primary
            pin = DualApproval.digest(cert)
            let extra = dir.appendingPathComponent("approvers")
            let names = (try? FileManager.default.contentsOfDirectory(atPath: extra.path)) ?? []
            var rows = [Phone]()
            for (ip, folder) in [(primary, dir)] + names.sorted().map({ ($0, extra.appendingPathComponent($0)) }) {
                guard ip.range(of: #"^100\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$"#, options: .regularExpression) != nil,
                      let data = try? Data(contentsOf: folder.appendingPathComponent("paired-phone")),
                      (try? P256.Signing.PublicKey(x963Representation: data)) != nil,
                      !rows.contains(where: { $0.data == data }) else { continue }
                rows.append(Phone(ip: ip, data: data))
            }
            phones = rows
        }
    }

    static func command() -> Never {
        func reply(_ result: [String:Any]) -> Never {
            guard let data = try? JSONSerialization.data(withJSONObject: result) else { exit(1) }
            FileHandle.standardOutput.write(data)
            exit(0)
        }
        do {
            let parent = getppid()
            let team = try migrationTeam(currentHelperIdentifier)
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            var output = stat()
            guard fstat(STDOUT_FILENO, &output) == 0, output.st_mode & S_IFMT == S_IFIFO else { throw PolicyError.invalid }
            let data = FileHandle.standardInput.readDataToEndOfFile()
            guard data.count <= 262144, let q = try JSONSerialization.jsonObject(with: data) as? [String:Any],
                  let op = q["op"] as? String else { throw PolicyError.invalid }
            let namespace = q["namespace"] as? String ?? ""
            if op == "phones" {
                let registry = try Registry()
                reply(["phones": registry.phones.map(\.label), "primary": registry.phones.contains { $0.ip == registry.primaryIP },
                       "phoneDetails": registry.phones.map { $0.displayInfo(primaryIP: registry.primaryIP) }])
            }
            if op == "pair", let ip = q["ip"] as? String {
                guard authorize(localized("Add approval phone \(ip) to Janus without changing existing device policies", "为 Janus 添加审批手机 \(ip)，已有设备的授权策略保持不变"), parent: parent) else { throw PolicyError.declined }
                reply([:])
            }
            let input = q["input"] as? String ?? "gui"
            if op == "show", let ids = q["ids"] as? [String] {
                if input == "tty" { _ = try credentialKeychain(input: input, parent: parent, allowUnlock: true) }
                var values = [String: Any]()
                for id in ids { values[id] = try load(account(id, namespace)).summary }
                reply(["policies": values])
            }
            // A single signed request binds the reviewed targets, mode and phone
            // keys. There is no reusable authorization token between commands.
            guard op == "set", let mode = q["mode"] as? String, let threshold = q["threshold"] as? Int,
                  let selection = q["approvers"] as? [String], ["gui", "tty"].contains(input),
                  ["local", "remote", "either", "both", "quorum"].contains(mode),
                  mode == "quorum" || threshold == 0,
                  mode != "local" || selection.isEmpty else { throw PolicyError.invalid }
            let devices: [[String:String]]
            if let batch = q["devices"] as? [[String:String]] {
                devices = batch
            } else if q["devices"] == nil, let id = q["id"] as? String, let name = q["name"] as? String,
                      let kind = q["kind"] as? String, let address = q["binding"] as? String {
                devices = [["id":id, "name":name, "kind":kind, "binding":address]]
            } else { throw PolicyError.invalid }
            guard !devices.isEmpty else { throw PolicyError.invalid }
            if input == "tty" { try setKeychainInteraction(false) }
            var selected = [Phone]()
            var pin = ""
            if mode != "local" {
                let registry = try Registry()
                pin = registry.pin
                if selection.isEmpty {
                    selected = mode == "quorum" ? registry.phones : registry.phones.filter { $0.ip == registry.primaryIP }
                } else {
                    for prefix in selection {
                        let matches = registry.phones.filter { $0.id.hasPrefix(prefix.lowercased()) }
                        guard prefix.count >= 16, matches.count == 1, let phone = matches.first else { throw PolicyError.invalid }
                        selected.append(phone)
                    }
                }
                guard !selected.isEmpty else { throw PolicyError.unpaired }
                if mode == "quorum" && Set(selected.map(\.id)).count < threshold { throw PolicyError.insufficient }
            }
            var changes = [Change]()
            var keys = Set<String>()
            var lines = [String]()
            for device in devices {
                guard let id = device["id"], !id.isEmpty, let name = device["name"],
                      let kind = device["kind"], let address = device["binding"],
                      ["ssh","agent","mysql","postgresql"].contains(kind),
                      [name, address, id].allSatisfy({ !$0.unicodeScalars.contains { $0.properties.generalCategory == .control || $0.properties.generalCategory == .format } })
                    else { throw PolicyError.invalid }
                let key = account(id, namespace)
                guard keys.insert(key).inserted else { throw PolicyError.invalid }
                let old = try load(key)
                let next = mode == "local" ? Self.local : Self(mode: mode, threshold: threshold,
                    approvers: selected.map(\.id), hostPin: pin, target: binding(kind, address), revision: UUID().uuidString)
                guard next.valid else { throw PolicyError.invalid }
                changes.append(Change(id: id, key: key, old: old, next: next))
                lines.append("\(name) [\(kind)] \(address) · \(old.mode) → \(mode)")
            }
            let count = changes.count
            let limit = mode == "quorum" ? " (\(threshold)/\(selected.count))" : ""
            let title = localized("Change connection approval for \(count) device(s) to \(mode)", "将 \(count) 台设备的连接授权改为 \(mode)") + limit
            let reason = ([title] + lines + selected.map(\.label)).joined(separator: "\n")
            if input == "tty" {
                try verifyTerminalOwner(reason, parent: parent)
            } else if let failure = ownerVerificationFailure(reason, parent: parent) {
                throw failure
            }
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            if mode != "local" {
                let live = try Registry()
                guard live.pin == pin, selected.allSatisfy({ phone in live.phones.contains { $0.id == phone.id && $0.ip == phone.ip } })
                    else { throw PolicyError.unpaired }
            }
            try commit(changes, read: load, write: { key, policy in try policy.save(key) })
            reply(["policies": Dictionary(uniqueKeysWithValues: changes.map { ($0.id, $0.next.summary) })])
        } catch CredentialInputError.cancelled { reply(["error": "cancelled"]) }
        catch CredentialInputError.timeout { reply(["error": "timeout"]) }
        catch CredentialInputError.unavailable { reply(["error": "unavailable"]) }
        catch CredentialInputError.invalid { reply(["error": "denied"]) }
        catch let error as PolicyError { reply(["error": error.rawValue]) }
        catch { reply(["error": "storage"]) }
    }
}
