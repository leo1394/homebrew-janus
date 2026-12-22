import CryptoKit
import Foundation

struct DualApprovalTests {
    static func main() throws {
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
        print("Native verification and approval decisions passed")
    }
}
