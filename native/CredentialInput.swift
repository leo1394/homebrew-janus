import Darwin
import Foundation
import Security

// The signed helper handles only one request per process. The SSH and
// database protocols own stdin/stdout. Neither may become a password source.
private var interrupted: sig_atomic_t = 0
private func interruptInput(_ signal: Int32) { interrupted = 1 }

enum CredentialInputError: Error {
    case unavailable, cancelled, mismatch, timeout, invalid
}

enum LoginKeychainError: Error {
    case locked, cancelled, invalid, timeout
    case failed(OSStatus)
}

// Only the GUI requests the system dialog. The explicit terminal path can
// ask for an existing system authorization before prompting for a password.
enum LoginKeychainRequest {
    case dialog, session
    case password(UnsafeRawBufferPointer)
}

private func withUnlockInteraction(_ operation: () -> OSStatus) throws -> OSStatus {
    let enabled = SecKeychainSetUserInteractionAllowed(true)
    guard enabled == errSecSuccess else { throw LoginKeychainError.failed(enabled) }
    let result = operation()
    let restored = SecKeychainSetUserInteractionAllowed(false)
    guard restored == errSecSuccess else { throw LoginKeychainError.failed(restored) }
    return result
}

func ensureLoginKeychainUnlocked(input: String, terminal: CredentialTerminal,
                                 allowUnlock: () -> Bool,
                                 isUnlocked: () throws -> Bool,
                                 unlock: (LoginKeychainRequest) -> OSStatus) throws {
    if try isUnlocked() { return }
    guard allowUnlock() else { throw LoginKeychainError.locked }
    guard getppid() == terminal.parent else { throw LoginKeychainError.cancelled }
    let result: OSStatus
    switch input {
    case "gui": result = unlock(.dialog)
    case "tty":
        do {
            let deadline = ProcessInfo.processInfo.systemUptime + terminal.timeout
            try terminal.confirmLoginKeychain(deadline: deadline)
            guard getppid() == terminal.parent, interrupted == 0 else { throw LoginKeychainError.cancelled }
            if try isUnlocked() { return }
            let automatic = try withUnlockInteraction { unlock(.session) }
            switch automatic {
            // macOS can report errSecAuthFailed for the no-password request.
            // A denial after entering a password is final.
            case errSecInteractionNotAllowed, errSecInteractionRequired, errSecAuthFailed:
                if try isUnlocked() { return }
                result = try terminal.unlockLoginKeychain(deadline: deadline) { unlock(.password($0)) }
            default: result = automatic
            }
        } catch CredentialInputError.cancelled { throw LoginKeychainError.cancelled }
        catch CredentialInputError.timeout { throw LoginKeychainError.timeout }
        catch CredentialInputError.unavailable { throw LoginKeychainError.locked }
        catch CredentialInputError.invalid { throw LoginKeychainError.invalid }
    default: throw LoginKeychainError.locked
    }
    guard getppid() == terminal.parent, interrupted == 0, result != errSecUserCanceled else { throw LoginKeychainError.cancelled }
    guard result == errSecSuccess else { throw LoginKeychainError.failed(result) }
    guard try isUnlocked() else { throw LoginKeychainError.locked }
}

struct CredentialTerminal {
    let parent: pid_t
    var timeout: TimeInterval = 180
    private static let confirmationKeys = "YyNn".utf8

    private func display(_ text: String, _ fd: Int32) throws {
        let safe = text.unicodeScalars.filter {
            $0 == "\n" || ($0.properties.generalCategory != .control && $0.properties.generalCategory != .format)
        }
        try Data(String(safe).utf8).withUnsafeBytes { bytes in
            var offset = 0
            while offset < bytes.count {
                let n = Darwin.write(fd, bytes.baseAddress!.advanced(by: offset), bytes.count - offset)
                guard n > 0 else { throw CredentialInputError.unavailable }
                offset += n
            }
        }
    }

    private func readLine(_ prompt: String, deadline: TimeInterval) throws -> Data {
        try withLine(prompt, deadline: deadline) { Data($0) }
    }

    private func withLine<T>(_ prompt: String, deadline: TimeInterval, confirmation: Bool = false,
                             consume: (UnsafeRawBufferPointer) throws -> T) throws -> T {
        let fd = open("/dev/tty", O_RDWR | O_NOCTTY | O_CLOEXEC | O_NONBLOCK)
        guard fd >= 0 else { throw CredentialInputError.unavailable }
        defer { close(fd) }
        var saved = termios()
        guard isatty(fd) == 1, tcgetpgrp(fd) == getpgrp(), tcgetattr(fd, &saved) == 0 else { throw CredentialInputError.unavailable }
        let signals = [SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGTSTP, SIGTTOU]
        let handlers = signals.map { signal($0, interruptInput) }
        defer { for (sig, handler) in zip(signals, handlers) { signal(sig, handler) } }
        var hidden = saved
        hidden.c_lflag &= ~tcflag_t(ECHO | ECHONL | ICANON | ISIG | IEXTEN)
        hidden.c_iflag &= ~tcflag_t(IXON | ISTRIP | INLCR | IGNCR)
        hidden.c_iflag |= tcflag_t(ICRNL)
        withUnsafeMutableBytes(of: &hidden.c_cc) { $0[Int(VMIN)] = 1; $0[Int(VTIME)] = 0 }
        guard tcsetattr(fd, TCSAFLUSH, &hidden) == 0 else { throw CredentialInputError.unavailable }
        defer {
            while tcsetattr(fd, TCSAFLUSH, &saved) != 0 && errno == EINTR {}
            try? display("\n", fd)
        }
        try display(prompt, fd)
        var bytes = [UInt8](repeating: 0, count: 16384)
        defer { bytes.withUnsafeMutableBytes { _ = memset_s($0.baseAddress!, $0.count, 0, $0.count) } }
        var used = 0
        while getppid() == parent && interrupted == 0 && tcgetpgrp(fd) == getpgrp() {
            guard ProcessInfo.processInfo.systemUptime < deadline else { throw CredentialInputError.timeout }
            var byte: UInt8 = 0
            let n = Darwin.read(fd, &byte, 1)
            if n < 0 && errno == EINTR { continue }
            if n < 0 && errno == EAGAIN { usleep(20_000); continue }
            guard n == 1 else { break }
            switch byte {
            case 10, 13:
                guard (confirmation || used > 0), getppid() == parent, interrupted == 0 else { throw CredentialInputError.cancelled }
                return try bytes.withUnsafeBytes { try consume(UnsafeRawBufferPointer(rebasing: $0.prefix(used))) }
            case 3, 4, 26: throw CredentialInputError.cancelled
            case 8, 21, 127:
                if used > 0 {
                    if byte == 21 { used = 0 }
                    else {
                        used -= 1
                        while used > 0 && bytes[used] & 0xc0 == 0x80 { used -= 1 }
                    }
                    if confirmation && used == 0 && Self.confirmationKeys.contains(bytes[0]) {
                        _ = Darwin.write(fd, "\u{8} \u{8}", 3)
                    }
                }
            default:
                guard byte >= 32, used < bytes.count else { throw CredentialInputError.invalid }
                // Keep kernel echo disabled. Only display the initial Y/N, never an arbitrary paste.
                if confirmation && used == 0 && Self.confirmationKeys.contains(byte) {
                    guard Darwin.write(fd, &byte, 1) == 1 else { throw CredentialInputError.unavailable }
                }
                bytes[used] = byte
                used += 1
            }
        }
        throw CredentialInputError.cancelled
    }

    fileprivate func confirmLoginKeychain(deadline: TimeInterval) throws {
        let question = localized("Unlock the macOS login Keychain to continue? [Y/n] ", "解锁 macOS 登录钥匙串以继续？[Y/n] ")
        let accepted = try withLine("\nJanus Confidential · " + question, deadline: deadline, confirmation: true) { reply in
            reply.isEmpty || ["y", "Y", "yes", "YES", "Yes"].contains { reply.elementsEqual($0.utf8) }
        }
        guard accepted else { throw CredentialInputError.cancelled }
    }

    fileprivate func unlockLoginKeychain(deadline: TimeInterval, _ unlock: (UnsafeRawBufferPointer) -> OSStatus) throws -> OSStatus {
        guard getppid() == parent, interrupted == 0 else { throw CredentialInputError.cancelled }
        guard ProcessInfo.processInfo.systemUptime < deadline else { throw CredentialInputError.timeout }
        let prompt = localized("macOS login Keychain password (hidden): ", "macOS 登录钥匙串密码（不回显）：")
        return try withLine(prompt, deadline: deadline) { password in
            guard !password.isEmpty, password.baseAddress != nil else { return errSecParam }
            return try withUnlockInteraction { unlock(password) }
        }
    }

    func password(_ details: String) throws -> Data {
        let deadline = ProcessInfo.processInfo.systemUptime + timeout
        var first = try readLine("\nJanus Confidential · \(details)\n" + localized("Password (hidden): ", "密码（不回显）："), deadline: deadline)
        defer { first.resetBytes(in: 0..<first.count) }
        var second = try readLine(localized("Confirm password (hidden): ", "确认密码（不回显）："), deadline: deadline)
        defer { second.resetBytes(in: 0..<second.count) }
        guard first == second else { throw CredentialInputError.mismatch }
        guard getppid() == parent && interrupted == 0 else { throw CredentialInputError.cancelled }
        return first
    }

    func choice(_ details: String, allowed: [String]) throws -> String {
        let prompt = localized("Type \(allowed.joined(separator: " or ")) to accept (hidden, Enter cancels): ",
                               "请输入 \(allowed.joined(separator: " 或 ")) 确认（不回显，回车取消）：")
        var reply = try readLine("\nJanus Confidential · \(details)\n" + prompt, deadline: ProcessInfo.processInfo.systemUptime + timeout)
        defer { reply.resetBytes(in: 0..<reply.count) }
        guard getppid() == parent, interrupted == 0, let choice = allowed.first(where: { reply.elementsEqual($0.utf8) }) else { throw CredentialInputError.cancelled }
        return choice
    }
}
