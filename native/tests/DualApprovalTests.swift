import CryptoKit
import Foundation

struct DualApprovalTests {
    static func main() throws {
        precondition(!useChinese && localized("Verify", "验证") == "Verify")
        precondition(ApprovalPolicy.local.valid && ApprovalPolicy.local.mode == "local" && ApprovalPolicy.local.approvers.isEmpty)
        let key = P256.Signing.PrivateKey()
        let phone = key.publicKey.x963Representation
        let ticket = Data("fresh".utf8)
        let ref = DualApproval.digest(ticket)
        let now = Int64(Date().timeIntervalSince1970)
        func check(_ action: String, pin: String = "pin", body: Data = ticket, time: Int64 = now,
                   expires: Int64 = now + 120, keyID: String = DualApproval.digest(phone)) throws -> Bool? {
            let message = "janus-approval-v1|pin|\(action)|\(ref)|\(time)"
            let sig = try key.signature(for: Data(message.utf8)).derRepresentation
            let reply = try JSONSerialization.data(withJSONObject: [
                "Action": action, "Ref": ref, "Time": time, "Signature": sig.base64EncodedString()
            ])
            return DualApproval.verify(reply, ticket: body, phone: phone, pin: pin, keyID: keyID, expires: expires)
        }
        let results = try [check("approve"), check("deny"), check("list"), check("approve", pin: "other"),
                           check("approve", body: Data("other".utf8)), check("approve", time: now - 60),
                           check("approve", expires: now), check("approve", keyID: "other")]
        guard results == [true, false, nil, nil, nil, nil, nil, nil] else { exit(1) }
        let a = DualApproval.digest(phone)
        let gateway = ApprovalPolicy.Phone(ip: "gateway", data: phone)
        let details = gateway.displayInfo(primaryIP: "gateway")
        precondition(details["primary"] as? Bool == true && details["endpoint"] as? String == "gateway")
        precondition(details["fingerprint"] as? String == a && gateway.label == "gateway · " + String(a.prefix(16)))
        let extra = ApprovalPolicy.Phone(ip: "100.64.0.3", data: phone)
        precondition(extra.displayInfo(primaryIP: "100.64.0.2")["primary"] as? Bool == false)
        let b = DualApproval.digest(P256.Signing.PrivateKey().publicKey.x963Representation)
        let c = DualApproval.digest(P256.Signing.PrivateKey().publicKey.x963Representation)
        func policy(_ mode: String, _ ids: [String], _ k: Int = 0) -> ApprovalPolicy {
            ApprovalPolicy(mode: mode, threshold: k, approvers: ids, hostPin: ref, target: ref, revision: UUID().uuidString)
        }
        for mode in ["remote", "either", "both"] {
            let config = policy(mode, [a])
            precondition(config.valid)
            let decision = DualApproval.Decision(config)
            decision.resolve("local", true)
            precondition(decision.result() == (mode == "either" ? true : nil))
            decision.resolve(a, true)
            precondition(decision.result() == true)
            let denied = DualApproval.Decision(config)
            denied.resolve(a, false)
            denied.resolve("local", true)
            precondition(denied.result() == false)
        }
        let both = DualApproval.Decision(policy("both", [a]))
        both.resolve(a, true)
        both.resolve(a, true)
        precondition(both.result() == nil)
        both.resolve("local", false)
        precondition(both.result() == false)
        precondition(!policy("quorum", [a, a], 2).valid)
        precondition(!policy("quorum", [a], 2).valid)
        let votes = DualApproval.Decision(policy("quorum", [a, b, c], 2))
        votes.resolve("local", true)
        votes.resolve("unknown", true)
        votes.resolve(a, true)
        votes.resolve(a, true)
        precondition(votes.result() == nil)
        votes.resolve(b, true)
        precondition(votes.result() == true)
        let target = policy("remote", [a])
        let changes = ["one","two"].map { ApprovalPolicy.Change(id: $0, key: $0, old: .local, next: target) }
        let original = ["one":ApprovalPolicy.local, "two":ApprovalPolicy.local]
        var saved = original
        try ApprovalPolicy.commit(changes, read: { saved[$0]! }, write: { saved[$0] = $1 })
        precondition(saved.values.allSatisfy { $0 == target })
        saved["one"] = .local
        do {
            try ApprovalPolicy.commit(changes, read: { saved[$0]! }, write: { _,_ in fatalError("wrote before preflight") })
            fatalError("stale policy accepted")
        } catch ApprovalPolicy.PolicyError.storage {}
        for failRollback in [false, true] {
            saved = original
            do {
                try ApprovalPolicy.commit(changes, read: { saved[$0]! }, write: { key, next in
                    if failRollback && key == "one" && next == .local { throw ApprovalPolicy.PolicyError.storage }
                    saved[key] = next
                    if key == "two" && next == target { throw ApprovalPolicy.PolicyError.storage }
                })
                fatalError("partial write reported success")
            } catch let error as ApprovalPolicy.PolicyError {
                precondition(error == (failRollback ? .partial : .storage))
                precondition((saved == original) == !failRollback)
            }
        }
        print("Native verification, approval decisions and batch rollback passed")
    }
}
