import AppKit
import CryptoKit
import Security
import UniformTypeIdentifiers

let tag = Data("com.janus.ai.approval.dev.apns.sandbox".utf8)
let query: [String: Any] = [
    kSecClass as String: kSecClassGenericPassword,
    kSecAttrService as String: "com.janus.ai.approval.dev.apns.sandbox",
    kSecAttrAccount as String: "Janus APNs Sandbox",
    kSecUseDataProtectionKeychain as String: false
]
let folder = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/JanusApproval")
let identifier = folder.appendingPathComponent("apns-id")

func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(1)
}

func existingKey() throws -> P256.Signing.PrivateKey? {
    var lookup = query
    lookup[kSecReturnData as String] = true
    var result: CFTypeRef?
    let status = SecItemCopyMatching(lookup as CFDictionary, &result)
    if status == errSecItemNotFound { return nil }
    guard status == errSecSuccess, var value = result as? Data else { fail("Janus Keychain lookup failed (\(status))") }
    defer { value.resetBytes(in: 0..<value.count) }
    return try P256.Signing.PrivateKey(rawRepresentation: value)
}

func setup() throws {
    let app = NSApplication.shared
    app.setActivationPolicy(.regular)
    app.activate(ignoringOtherApps: true)
    let panel = NSOpenPanel()
    panel.title = "Janus Approval · Set Up Push Notifications"
    panel.message = "Select the Apple .p8 file for Janus Sandbox. After confirmation, Janus will store the signing key in this Mac’s login Keychain for push notifications."
    panel.allowedContentTypes = [UTType(filenameExtension: "p8")!]
    panel.allowsMultipleSelection = false
    panel.canChooseDirectories = false
    guard panel.runModal() == .OK, let url = panel.url else { fail("Setup cancelled") }
    let name = url.deletingPathExtension().lastPathComponent
    let alert = NSAlert()
    alert.messageText = "Confirm Janus Sandbox Key"
    alert.informativeText = "For com.janus.ai.approval.dev only\nTeam 9DL29GTL2M\nVerify the Key ID. The key stays in this Mac’s Keychain and is never sent to Builder."
    let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 26))
    field.placeholderString = "Apple Key ID"
    if name.hasPrefix("AuthKey_") { field.stringValue = String(name.dropFirst(8).prefix(10)) }
    alert.accessoryView = field
    alert.addButton(withTitle: "Import into Keychain")
    alert.addButton(withTitle: "Cancel")
    guard alert.runModal() == .alertFirstButtonReturn else { fail("Setup cancelled") }
    let id = field.stringValue
    guard id.utf8.count == 10, id.allSatisfy({ $0.isASCII && ($0.isUppercase || $0.isNumber) }) else { fail("Invalid Key ID") }
    guard let size = try url.resourceValues(forKeys: [.fileSizeKey]).fileSize, (100...1024).contains(size) else { fail("Invalid file size") }
    let decoded = try P256.Signing.PrivateKey(pemRepresentation: String(contentsOf: url, encoding: .utf8))
    try storeKey(decoded)
    try Data(id.utf8).write(to: identifier, options: .atomic)
    print("Janus signing self-check passed")
}

func storeKey(_ decoded: P256.Signing.PrivateKey) throws {
    if try existingKey() == nil {
        var item = query
        item[kSecValueData as String] = decoded.rawRepresentation
        item[kSecAttrLabel as String] = "Janus Approval – APNs Sandbox"
        let status = SecItemAdd(item as CFDictionary, nil)
        guard status == errSecSuccess else { fail("Janus Keychain storage failed (\(status))") }
    }
    guard let saved = try existingKey(), decoded.publicKey.isValidSignature(try saved.signature(for: tag), for: tag) else {
        fail("Existing Janus key differs, no replacement made")
    }
}

func encoded(_ text: String) -> String {
    Data(text.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "").replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
}

func sign() throws {
    guard isatty(STDIN_FILENO) == 0, isatty(STDOUT_FILENO) == 0, let message = readLine(), message.count < 256 else { fail("Requires provider pipe") }
    let id = try String(contentsOf: identifier, encoding: .utf8)
    let header = encoded("{\"alg\":\"ES256\",\"kid\":\"\(id)\"}")
    let now = Int(Date().timeIntervalSince1970)
    guard ((now-10)...(now+1)).contains(where: { stamp in
        message == header + "." + encoded("{\"iss\":\"9DL29GTL2M\",\"iat\":\(stamp)}")
    }) else { fail("Unexpected signing input") }
    guard let key = try existingKey() else { fail("Janus Keychain item unavailable") }
    FileHandle.standardOutput.write(try key.signature(for: Data(message.utf8)).rawRepresentation)
}

do {
    switch CommandLine.arguments.dropFirst().first {
    case "setup": try setup()
    case "sign": try sign()
    default: fail("Use setup to configure Janus APNs")
    }
} catch { fail("Janus key operation failed. Check the selected Apple APNs file and Keychain.") }
