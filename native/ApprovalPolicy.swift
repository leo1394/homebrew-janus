import CryptoKit
import Darwin
import Foundation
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

    enum PolicyError: String, Error { case invalid, insufficient, unpaired, declined, storage }

    struct Phone {
        let ip: String
        let data: Data
        var id: String { DualApproval.digest(data) }
        var label: String { ip + " · " + id.prefix(16) }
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
                reply(["phones": try Registry().phones.map(\.label)])
            }
            if op == "pair", let ip = q["ip"] as? String {
                guard authorize("为 Janus 添加审批手机 \(ip)，已有设备的授权策略保持不变", parent: parent) else { throw PolicyError.declined }
                reply([:])
            }
            if op == "show", let ids = q["ids"] as? [String] {
                var values = [String: Any]()
                for id in ids { values[id] = try load(account(id, namespace)).summary }
                reply(["policies": values])
            }
            guard op == "set", let id = q["id"] as? String, let name = q["name"] as? String,
                  let kind = q["kind"] as? String, let address = q["binding"] as? String,
                  let mode = q["mode"] as? String, let threshold = q["threshold"] as? Int,
                  let selection = q["approvers"] as? [String], !id.isEmpty,
                  ["ssh","agent","mysql","postgresql"].contains(kind) else { throw PolicyError.invalid }
            let key = account(id, namespace)
            let old = try load(key)
            var next = Self.local
            var details = ""
            if mode != "local" {
                let registry = try Registry()
                var selected = [Phone]()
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
                next = Self(mode: mode, threshold: threshold, approvers: selected.map(\.id), hostPin: registry.pin,
                            target: binding(kind, address), revision: UUID().uuidString)
                guard next.valid else { throw PolicyError.invalid }
                details = mode == "quorum" ? "（\(threshold)/\(selected.count)）" : ""
                details += "\n" + selected.map(\.label).joined(separator: "\n")
            }
            let change = "修改 \(kind) 设备 \(name) 的连接授权\n\(address)\n\(old.mode) → \(mode)\(details)"
            guard authorize(change, parent: parent) else { throw PolicyError.declined }
            _ = try checkedMigrationParent(parent, team, expectedIdentifier: "com.janus.ai.confidential.cli")
            guard try load(key) == old else { throw PolicyError.storage }
            try next.save(key)
            guard try load(key) == next else { throw PolicyError.storage }
            reply(["policies": [id: next.summary]])
        } catch let error as PolicyError { reply(["error": error.rawValue]) }
        catch { reply(["error": "storage"]) }
    }
}
