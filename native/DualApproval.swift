import CryptoKit
import Darwin
import Foundation
import LocalAuthentication
import Security

// Only the native verifier can authorize a connection. The relay carries
// public tickets and signed decisions, never passwords or policy changes.
enum DualApproval {
    static func digest(_ data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }

    private struct Receipt: Decodable {
        let Action, Ref, Signature: String
        let Time: Int64
    }

    static func verify(_ data: Data, ticket: Data, phone: Data, pin: String, keyID: String, expires: Int64) -> Bool? {
        let now = Int64(Date().timeIntervalSince1970)
        guard now < expires, digest(phone) == keyID,
              let q = try? JSONDecoder().decode(Receipt.self, from: data),
              q.Time >= now - 30, q.Time <= now + 30, q.Time < expires, q.Ref == digest(ticket),
              q.Action == "approve" || q.Action == "deny",
              let key = try? P256.Signing.PublicKey(x963Representation: phone),
              let bytes = Data(base64Encoded: q.Signature),
              let signature = try? P256.Signing.ECDSASignature(derRepresentation: bytes) else { return nil }
        let message = "janus-approval-v1|\(pin)|\(q.Action)|\(q.Ref)|\(q.Time)"
        guard key.isValidSignature(signature, for: Data(message.utf8)) else { return nil }
        return q.Action == "approve"
    }

    final class Decision: @unchecked Sendable {
        private let lock = NSLock()
        private let mode: String
        private let required: Int
        private var pending: Set<String>
        private var votes = 0
        private var value: Bool?

        init(_ policy: ApprovalPolicy) {
            mode = policy.mode
            required = mode == "quorum" ? policy.threshold : mode == "both" ? 2 : 1
            pending = Set(policy.approvers)
            if ["both", "either", "local"].contains(mode) { pending.insert("local") }
        }

        func resolve(_ voter: String, _ answer: Bool?) {
            lock.lock(); defer { lock.unlock() }
            guard value == nil, pending.remove(voter) != nil else { return }
            if answer == false { value = false; return }
            if answer == true { votes += 1 }
            if votes >= required { value = true }
            else if votes + pending.count < required { value = false }
        }

        func result() -> Bool? {
            lock.lock(); defer { lock.unlock() }
            return value
        }
    }

    private static func relay(_ fields: [String: Any], _ phone: Data, _ pin: String, _ expires: Int64, _ decision: Decision) -> FileHandle? {
        let keyID = digest(phone)
        let dir = ApprovalPolicy.directory
        var fields = fields
        fields["KeyID"] = keyID
        guard let ticket = try? JSONSerialization.data(withJSONObject: fields, options: .sortedKeys) else { return nil }
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        let path = dir.appendingPathComponent("connect.sock").path.utf8CString
        guard path.count <= MemoryLayout.size(ofValue: address.sun_path) else { return nil }
        withUnsafeMutableBytes(of: &address.sun_path) { dest in
            path.withUnsafeBytes { dest.copyBytes(from: $0) }
        }
        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return nil }
        let socket = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        var flag: Int32 = 1
        var timeout = timeval(tv_sec: 2, tv_usec: 0)
        guard setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &flag, socklen_t(MemoryLayout.size(ofValue: flag))) == 0,
              setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, socklen_t(MemoryLayout.size(ofValue: timeout))) == 0 else { return nil }
        let connected = withUnsafePointer(to: &address) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connected == 0 else { return nil }
        do { try socket.write(contentsOf: ticket + Data([10])) } catch { return nil }
        DispatchQueue.global(qos: .userInitiated).async {
            defer { decision.resolve(keyID, nil) }
            var reply = Data()
            do {
                while reply.count < 2048 {
                    guard let part = try socket.read(upToCount: 2048 - reply.count), !part.isEmpty else { return }
                    reply.append(part)
                    if reply.last == 10 {
                        if let allowed = verify(reply, ticket: ticket, phone: phone, pin: pin, keyID: keyID, expires: expires) {
                            decision.resolve(keyID, allowed)
                        }
                        return
                    }
                }
            } catch { return }
        }
        return socket
    }

    static func authorizeConnection(_ reason: String, _ address: String, _ parent: pid_t, id: String, name: String,
                                    kind: String, namespace: String, database: String = "", transport: String = "",
                                    migration: Bool = false) -> Bool {
        let account = ApprovalPolicy.account(id, namespace)
        guard let policy = try? ApprovalPolicy.load(account) else { return false }
        if policy.mode == "local" {
            return authorize(reason, parent: parent) && (try? ApprovalPolicy.load(account)) == policy
        }
        guard !migration, getppid() == parent,
              policy.target == ApprovalPolicy.binding(kind, address) else { return false }
        let registry = try? ApprovalPolicy.Registry()
        let decision = Decision(policy)
        let context = LAContext()
        context.touchIDAuthenticationAllowableReuseDuration = 0
        defer { context.invalidate() }
        let expires = Int64(Date().timeIntervalSince1970) + 120
        let deadline = DispatchTime.now() + .seconds(120)
        var nonce = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, 32, &nonce) == errSecSuccess else { return false }
        // Scope is a signed protocol value matched verbatim by the approval service.
        let scope: String
        let resource: String
        switch kind {
        case "mysql":
            scope = "允许本机 Agent 只读访问，写入需另行授权"
            resource = "All databases and tables accessible to this account"
        case "postgresql":
            scope = "允许本机 Agent 只读访问当前 PostgreSQL 数据库"
            resource = database.isEmpty ? "Default database" : database
        case "ssh":
            scope = "允许完整 SSH 交互终端访问"
            resource = "SSH"
        case "agent":
            scope = "允许建立 Agent SSH 传输，应用身份验证仍须单独完成"
            resource = "Agent"
        default: return false
        }
        let mode = policy.mode == "quorum" ? "quorum \(policy.threshold)/\(policy.approvers.count)" : policy.mode
        let revision = [kind, transport, mode].filter { !$0.isEmpty }.joined(separator: " · ")
        let fields: [String: Any] = [
            "Host": registry?.host ?? "", "Actor": "Janus · macOS", "Device": name, "Address": address,
            "Database": resource, "Revision": revision, "Scope": scope, "HostPin": policy.hostPin,
            "DeviceID": id, "PolicyRevision": policy.revision, "Mode": policy.mode,
            "Threshold": policy.threshold, "Voters": policy.approvers.count,
            "Challenge": digest(Data(nonce)), "Expires": expires
        ]
        var channels = [FileHandle]()
        defer { for channel in channels { _ = shutdown(channel.fileDescriptor, SHUT_RDWR) } }
        for voter in policy.approvers {
            guard let registry, registry.pin == policy.hostPin,
                  let phone = registry.phones.first(where: { $0.id == voter }),
                  let channel = relay(fields, phone.data, policy.hostPin, expires, decision) else {
                decision.resolve(voter, nil)
                continue
            }
            channels.append(channel)
        }
        if ["either","both"].contains(policy.mode), decision.result() == nil {
            if context.canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) {
                let notice = policy.mode == "both" ? "\nBoth this Mac and your phone must approve. Either can deny the request." :
                    (channels.isEmpty ? "\nPhone unavailable. You can approve on this Mac." : "\nRespond on this Mac or your paired iPhone. The first decision takes effect.")
                context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason + notice) { allowed, _ in
                    decision.resolve("local", allowed)
                }
            } else { decision.resolve("local", nil) }
        }
        while getppid() == parent && DispatchTime.now() < deadline && Int64(Date().timeIntervalSince1970) < expires {
            if let answer = decision.result() { return answer && (try? ApprovalPolicy.load(account)) == policy }
            RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.02))
        }
        return false
    }
}
