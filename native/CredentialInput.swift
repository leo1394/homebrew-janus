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

// The terminal probe supplies zero bytes, never a stored password. Its
// result reports an unlock, not how macOS authorized it.
enum LoginKeychainRequest {
    case dialog, withoutPassword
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
            let automatic = try withUnlockInteraction { unlock(.withoutPassword) }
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

    private func withLine<T>(_ prompt: String, deadline: TimeInterval, choices: [String] = [],
                             allowEmpty: Bool = false, verificationCode: Bool = false,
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
        var used = 0, visible = 0
        defer {
            if verificationCode {
                for _ in 0..<visible { _ = Darwin.write(fd, "\u{8} \u{8}", 3) }
            }
        }
        while getppid() == parent && interrupted == 0 && tcgetpgrp(fd) == getpgrp() {
            guard ProcessInfo.processInfo.systemUptime < deadline else { throw CredentialInputError.timeout }
            var byte: UInt8 = 0
            let n = Darwin.read(fd, &byte, 1)
            if n < 0 && errno == EINTR { continue }
            if n < 0 && errno == EAGAIN { usleep(20_000); continue }
            guard n == 1 else { break }
            switch byte {
            case 10, 13:
                guard (allowEmpty || used > 0), getppid() == parent, interrupted == 0 else { throw CredentialInputError.cancelled }
                return try bytes.withUnsafeBytes { try consume(UnsafeRawBufferPointer(rebasing: $0.prefix(used))) }
            case 3, 4, 26: throw CredentialInputError.cancelled
            case 8, 21, 127:
                if used > 0 {
                    if byte == 21 { used = 0 }
                    else {
                        used -= 1
                        while used > 0 && bytes[used] & 0xc0 == 0x80 { used -= 1 }
                    }
                    while visible > used {
                        guard Darwin.write(fd, "\u{8} \u{8}", 3) == 3 else { throw CredentialInputError.unavailable }
                        visible -= 1
                    }
                }
            default:
                guard byte >= 32, used < bytes.count else { throw CredentialInputError.invalid }
                bytes[used] = byte
                used += 1
                // Only public choices and the six visible MFA digits permit echo.
                let showDigit = verificationCode && used <= 6 && (48...57).contains(byte)
                if visible == used - 1 && (showDigit || choices.contains(where: { $0.utf8.starts(with: bytes.prefix(used)) })) {
                    guard Darwin.write(fd, &byte, 1) == 1 else { throw CredentialInputError.unavailable }
                    visible += 1
                }
            }
        }
        throw CredentialInputError.cancelled
    }

    func agentCode(_ details: String) throws -> Data {
        let prompt = localized("6-digit verification code (visible, Enter to submit): ",
                               "6 位验证码（回显，回车提交）：")
        let deadline = ProcessInfo.processInfo.systemUptime + timeout
        return try withLine("\nJanus Confidential · \(details)\n" + prompt, deadline: deadline, verificationCode: true) { bytes in
            guard bytes.count == 6, bytes.allSatisfy({ (48...57).contains($0) }) else { throw CredentialInputError.invalid }
            return Data(bytes)
        }
    }

    fileprivate func confirmLoginKeychain(deadline: TimeInterval) throws {
        let question = localized("Allow macOS to unlock the login Keychain (a password may not be required)? [Y/n] ", "允许 macOS 解锁登录钥匙串（可能无需输入密码）？[Y/n] ")
        let yes = ["y", "Y", "yes", "YES", "Yes"]
        let accepted = try withLine("\nJanus Confidential · " + question, deadline: deadline, choices: yes + ["n", "N", "no", "NO", "No"], allowEmpty: true) { reply in
            reply.isEmpty || yes.contains { reply.elementsEqual($0.utf8) }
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

    // A policy change requires fresh owner verification. Do not reuse the
    // Keychain unlock result or return the account password to the caller.
    func verifyOwner(_ details: String, account: String, verify: (UnsafeRawBufferPointer) throws -> Bool) throws -> Bool {
        let deadline = ProcessInfo.processInfo.systemUptime + timeout
        let prompt = localized("macOS login password for \(account) (hidden, Enter cancels): ",
                               "macOS 账户 \(account) 的登录密码（不回显，回车取消）：")
        return try withLine("\nJanus Confidential · \(details)\n" + prompt, deadline: deadline) { bytes in
            guard !bytes.isEmpty, !bytes.contains(0) else { throw CredentialInputError.invalid }
            let ok = try verify(bytes)
            guard getppid() == parent, interrupted == 0 else { throw CredentialInputError.cancelled }
            guard ProcessInfo.processInfo.systemUptime < deadline else { throw CredentialInputError.timeout }
            return ok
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
        let prompt = localized("Type \(allowed.joined(separator: " or ")) to accept (Enter cancels): ",
                               "请输入 \(allowed.joined(separator: " 或 ")) 确认（回车取消）：")
        return try withLine("\nJanus Confidential · \(details)\n" + prompt, deadline: ProcessInfo.processInfo.systemUptime + timeout, choices: allowed) { reply in
            guard let choice = allowed.first(where: { reply.elementsEqual($0.utf8) }) else { throw CredentialInputError.cancelled }
            return choice
        }
    }
}
