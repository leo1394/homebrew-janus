import Darwin
import Foundation

// The signed helper handles only one request per process. The SSH and
// database protocols own stdin/stdout. Neither may become a password source.
private var interrupted: sig_atomic_t = 0
private func interruptInput(_ signal: Int32) { interrupted = 1 }

enum CredentialInputError: Error {
    case unavailable, cancelled, mismatch, timeout, invalid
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
                guard used > 0 else { throw CredentialInputError.cancelled }
                return Data(bytes.prefix(used))
            case 3, 4, 26: throw CredentialInputError.cancelled
            case 8, 127:
                if used > 0 {
                    used -= 1
                    while used > 0 && bytes[used] & 0xc0 == 0x80 { used -= 1 }
                }
            case 21: used = 0
            default:
                guard byte >= 32, used < bytes.count else { throw CredentialInputError.invalid }
                bytes[used] = byte
                used += 1
            }
        }
        throw CredentialInputError.cancelled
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
