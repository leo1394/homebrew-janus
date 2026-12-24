// Sign only the versioned Janus checksum manifest with the same Keychain
// identity used for codesign. The private key never leaves Security.framework.
import Foundation
import Security
import CryptoKit

func stop(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(1)
}
let args = CommandLine.arguments
guard args.count == 4, args[2].range(of: #"^[0-9]+\.[0-9]+\.[0-9]+$"#, options: .regularExpression) != nil else {
    stop("Expected signing identity fingerprint, version and SHA256SUMS")
}
let manifest = try Data(contentsOf: URL(fileURLWithPath: args[3]))
guard !manifest.isEmpty, manifest.count <= 1 << 20 else { stop("Invalid manifest size") }
let domain = "Janus Confidential CLI release v1\nhttps://github.com/leo1394/homebrew-janus\nv" + args[2] + "\n"
let query: [String: Any] = [kSecClass as String: kSecClassIdentity, kSecReturnRef as String: true,
                             kSecMatchLimit as String: kSecMatchLimitAll]
var result: CFTypeRef?
guard SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess,
      let identities = result as? [SecIdentity] else { stop("Cannot find code signing identity") }
for identity in identities {
    var cert: SecCertificate?
    guard SecIdentityCopyCertificate(identity, &cert) == errSecSuccess, let cert else { continue }
    // Match the identity identifier returned by security find-identity.
    let identifier = Insecure.SHA1.hash(data: SecCertificateCopyData(cert) as Data).map { String(format: "%02X", $0) }.joined()
    guard identifier == args[1].uppercased() else { continue }
    var key: SecKey?
    guard SecIdentityCopyPrivateKey(identity, &key) == errSecSuccess, let key else { stop("Signing identity unavailable") }
    let message = Data(domain.utf8) + manifest
    guard let signature = SecKeyCreateSignature(key, .rsaSignatureMessagePKCS1v15SHA256, message as CFData, nil) else {
        stop("Cannot sign release manifest")
    }
    FileHandle.standardOutput.write(signature as Data)
    exit(0)
}
stop("Selected signing identity not found")
