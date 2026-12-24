"""Exercise production terminal and interaction policy without accessing stored credentials."""
import os
import pathlib
import pty
import select
import signal
import subprocess
import tempfile
import termios
import time

signal.alarm(30)

root = pathlib.Path(__file__).resolve().parents[2]
fixture = r'''
import Darwin
import Foundation
import Security

// JANUS_PROMPT_LANGUAGE
let mode = CommandLine.arguments[1]
var original = termios()
let terminal = tcgetattr(2, &original) == 0
let terminalUnlock = mode.hasPrefix("unlock") && !mode.hasPrefix("unlock-gui")
func interactionAllowed() -> Bool {
    var allowed: DarwinBoolean = false
    precondition(SecKeychainGetUserInteractionAllowed(&allowed) == errSecSuccess)
    return allowed.boolValue
}
if terminalUnlock { precondition(SecKeychainSetUserInteractionAllowed(false) == errSecSuccess) }
func finish(_ code: Int32) -> Never {
    if terminalUnlock && interactionAllowed() { exit(20) }
    var restored = termios()
    if terminal {
        guard tcgetattr(2, &restored) == 0,
              memcmp(&original, &restored, MemoryLayout<termios>.size) == 0 else { exit(12) }
    }
    exit(code)
}
let tty = CredentialTerminal(parent: getppid(), timeout: mode.hasSuffix("timeout") ? 0.4 : 5)
do {
    if mode.hasPrefix("unlock") {
        var checks = 0
        var attempts = 0
        var automatic = 0
        let gui = mode.hasPrefix("unlock-gui")
        let input = gui ? "gui" : mode == "unlock-unavailable" ? "unavailable" : "tty"
        try ensureLoginKeychainUnlocked(input: input, terminal: tty, allowUnlock: { mode != "unlock-restricted" }, isUnlocked: {
            if terminalUnlock && interactionAllowed() { exit(21) }
            checks += 1
            return mode == "unlock-open" || (mode == "unlock-race" && checks == 2) ||
                (mode == "unlock-without-password" && automatic == 1) || (attempts == 1 && mode != "unlock-still-locked")
        }, unlock: { request in
            if case .withoutPassword = request {
                guard !gui && interactionAllowed() && automatic == 0 && attempts == 0 && checks == 2 else { exit(24) }
                automatic += 1
                if mode == "unlock-auto-denied" { return errSecNoSuchKeychain }
                if mode == "unlock-wrong" { return errSecAuthFailed }
                if mode == "unlock-auto-cancel" { return errSecUserCanceled }
                if mode == "unlock-without-password" || mode == "unlock-auto-locked" { return errSecSuccess }
                return mode == "unlock-edit" ? errSecInteractionRequired : errSecInteractionNotAllowed
            }
            attempts += 1
            guard attempts == 1 else { finish(13) }
            if gui {
                guard case .dialog = request else { finish(14) }
                return mode == "unlock-gui-cancel" ? errSecUserCanceled : errSecSuccess
            }
            guard automatic == 1 && interactionAllowed(), case .password(let bytes) = request, bytes.elementsEqual("fixture-keychain".utf8) else { exit(15) }
            if mode == "unlock-interaction" { return errSecInteractionNotAllowed }
            return mode == "unlock-wrong" ? errSecAuthFailed : errSecSuccess
        })
        if mode == "unlock-open" { finish(checks == 1 && attempts == 0 && automatic == 0 ? 0 : 16) }
        if mode == "unlock-race" { finish(checks == 2 && attempts == 0 && automatic == 0 ? 0 : 16) }
        if mode == "unlock-without-password" { finish(checks == 3 && attempts == 0 && automatic == 1 ? 0 : 16) }
        guard checks == (gui ? 2 : 4) && attempts == 1 else { finish(17) }
        if gui { finish(0) }
        guard mode == "unlock" || mode == "unlock-edit" else { finish(18) }
    }
    if mode.hasPrefix("mfa") {
        var code = try tty.agentCode("Codex Agent (test)\nuser@example.test:22")
        guard code == Data("012345".utf8) else { finish(27) }
        code.resetBytes(in: 0..<code.count)
    } else if mode.hasPrefix("owner") {
        var checks = 0
        let ok = try tty.verifyOwner("Change 2 devices", account: "runner") { bytes in
            checks += 1
            return bytes.elementsEqual("fixture-owner".utf8)
        }
        guard checks == 1 else { finish(25) }
        finish(ok ? 0 : 26)
    } else if mode == "trust" {
        guard try tty.choice("SHA256:example\u{1B}[2J", allowed: ["yes"]) == "yes" else { finish(10) }
    } else if mode.hasPrefix("trust-") {
        let reply = try tty.choice("Database", allowed: ["once", "remember"])
        guard mode == "trust-" + reply else { finish(10) }
    } else {
        var data = try tty.password("unit fixture")
        guard data == Data("fixture-测试".utf8) else { finish(11) }
        data.resetBytes(in: 0..<data.count)
    }
    finish(0)
} catch CredentialInputError.cancelled { finish(2) }
catch CredentialInputError.mismatch { finish(3) }
catch CredentialInputError.timeout { finish(4) }
catch CredentialInputError.unavailable { finish(5) }
catch CredentialInputError.invalid { finish(6) }
catch LoginKeychainError.cancelled { finish(7) }
catch LoginKeychainError.failed(let status) {
    if status == errSecInteractionNotAllowed { finish(22) }
    finish(status == errSecAuthFailed ? 8 : 23)
}
catch LoginKeychainError.locked { finish(9) }
catch LoginKeychainError.timeout { finish(19) }
'''
sample = "fixture-测试".encode()


def run(binary, mode, expected):
    master, slave = pty.openpty()
    child = os.fork()
    if child == 0:
        os.close(master)
        os.login_tty(slave)
        # Match the helper protocol. stdin is not the terminal.
        os.dup2(os.open(os.devnull, os.O_RDONLY), 0)
        os.execl(binary, binary, mode, "-AppleLanguages", "(zh-Hans)")
    transcript = bytearray()
    deadline = time.monotonic() + 8

    def until(marker):
        while marker not in transcript:
            assert time.monotonic() < deadline, mode
            if select.select([master], [], [], 0.1)[0]:
                transcript.extend(os.read(master, 4096))
        assert not termios.tcgetattr(slave)[3] & termios.ECHO, mode

    try:
        no_password = ("unlock-decline", "unlock-paste", "unlock-without-password", "unlock-race", "unlock-auto-denied",
                       "unlock-auto-locked", "unlock-auto-cancel")
        no_prompt = ("unlock-open", "unlock-unavailable", "unlock-restricted", "unlock-gui", "unlock-gui-cancel")
        if mode.startswith("unlock") and mode not in no_prompt:
            until(b"[Y/n]")
            if mode == "unlock":
                os.write(master, b"\n")
            elif mode == "unlock-paste":
                os.write(master, b"fixture-accidental-paste\n")
            else:
                reply = b"n" if mode == "unlock-decline" else b"y"
                if mode == "unlock-edit":
                    os.write(master, b"N\x7f")
                    until(b"[Y/n] N\x08 \x08")
                os.write(master, reply)
                until((b"\x08" if mode == "unlock-edit" else b"[Y/n] ") + reply)
                os.write(master, b"\n")
            if mode not in no_password:
                until(b"Keychain password (hidden)")
                if mode != "unlock-timeout":
                    os.write(master, b"fixture-keychain" + (b"\x03" if mode == "unlock-control" else b"\n"))
        if mode.startswith("mfa"):
            marker = b"6-digit verification code (visible, Enter to submit): "
            until(marker)
            assert b"Codex Agent (test)" in transcript and b"user@example.test:22" in transcript
            if mode in ("mfa", "mfa-edit"):
                if mode == "mfa-edit":
                    os.write(master, b"91\x7f\x15")
                    marker += b"91" + b"\x08 \x08"*2
                    until(marker)
                os.write(master, b"012")
                until(marker + b"012")
                os.write(master, b"345")
                until(marker + b"012345")
                os.write(master, b"\n")
            elif mode != "mfa-timeout":
                os.write(master, {"mfa-short": b"01234\n", "mfa-long": b"0123456\n",
                                  "mfa-invalid": b"012fixture-accidental-paste\n",
                                  "mfa-cancel": b"01\x03", "mfa-empty": b"\n"}[mode])
        elif mode.startswith("owner"):
            until(b"macOS login password for runner (hidden, Enter cancels)")
            assert b"Change 2 devices" in transcript
            if mode == "owner-denied":
                os.write(master, b"fixture-wrong\n")
            elif mode == "owner-cancel":
                os.write(master, b"\n")
            elif mode != "owner-timeout":
                os.write(master, b"fixture-owner\n")
        elif mode.startswith("trust"):
            until(b"(Enter cancels): ")
            if mode == "trust-invalid":
                os.write(master, b"oncefixture-accidental-paste\n")
            elif mode == "trust-empty":
                os.write(master, b"\n")
            else:
                reply = b"yes" if mode == "trust" else mode[6:].encode()
                marker = b"(Enter cancels): "
                if mode == "trust-remember":
                    os.write(master, b"onc\x7f\x15")
                    marker += b"onc" + b"\x08 \x08"*3
                os.write(master, reply)
                until(marker + reply)
                os.write(master, b"\n")
        elif not mode.startswith("unlock") or mode in ("unlock", "unlock-edit"):
            until(b"Password (hidden)")
            if mode == "signal":
                os.kill(child, signal.SIGTERM)
            elif mode == "control":
                os.write(master, sample + b"\x03")
            elif mode == "oversize":
                os.write(master, b"a" * 16385)
            elif mode == "empty":
                os.write(master, b"\n")
            elif mode != "timeout":
                os.write(master, sample + b"\n")
                until(b"Confirm password")
                os.write(master, (sample if mode in ("match", "unlock", "unlock-edit") else b"different") + b"\n")
        while True:
            pid, status = os.waitpid(child, os.WNOHANG)
            if pid:
                child = 0
                assert os.waitstatus_to_exitcode(status) == expected, (mode, status)
                break
            assert time.monotonic() < deadline, mode
            if select.select([master], [], [], 0.02)[0]:
                transcript.extend(os.read(master, 4096))
        while select.select([master], [], [], 0)[0]:
            chunk = os.read(master, 4096)
            if not chunk:
                break
            transcript.extend(chunk)
        assert b"fixture-" not in transcript and b"different" not in transcript and b"\x1b" not in transcript
        if mode in ("mfa", "mfa-edit", "mfa-long"):
            assert b"012345" + b"\x08 \x08"*6 in transcript, mode
        if mode == "mfa-cancel":
            assert b"01" + b"\x08 \x08"*2 in transcript, mode
        if mode.startswith("unlock") and mode not in ("unlock", "unlock-edit"):
            assert b"unit fixture" not in transcript, mode
        if mode in no_prompt + no_password:
            assert b"Keychain password" not in transcript, mode
        if mode in no_prompt:
            assert b"[Y/n]" not in transcript, mode
    finally:
        os.close(slave)
        os.close(master)
        if child:
            try:
                os.kill(child, signal.SIGKILL)
                os.waitpid(child, 0)
            except ProcessLookupError:
                pass


with tempfile.TemporaryDirectory() as work:
    main = pathlib.Path(work) / "main.swift"
    source = (root / "native/main.swift").read_text()
    language = source[source.index("let useChinese ="):source.index("func loginKeychain()")]
    main.write_text(fixture.replace("// JANUS_PROMPT_LANGUAGE", language))
    binary = os.path.join(work, "test")
    subprocess.run(["swiftc", "-module-cache-path", root / "build/module-cache",
                    root / "native/CredentialInput.swift", main, "-o", binary], check=True)
    for mode, code in [("match", 0), ("mismatch", 3), ("control", 2), ("signal", 2),
                       ("timeout", 4), ("empty", 2), ("oversize", 6), ("trust", 0),
                       ("trust-once", 0), ("trust-remember", 0), ("trust-invalid", 2), ("trust-empty", 2),
                       ("owner", 0), ("owner-denied", 26), ("owner-cancel", 2), ("owner-timeout", 4),
                       ("mfa", 0), ("mfa-edit", 0), ("mfa-short", 6), ("mfa-long", 6),
                       ("mfa-invalid", 6), ("mfa-cancel", 2), ("mfa-timeout", 4), ("mfa-empty", 2),
                       ("unlock", 0), ("unlock-decline", 7), ("unlock-control", 7),
                       ("unlock-edit", 0), ("unlock-interaction", 22), ("unlock-paste", 7),
                       ("unlock-without-password", 0), ("unlock-race", 0), ("unlock-auto-locked", 9),
                       ("unlock-auto-denied", 23), ("unlock-auto-cancel", 7),
                       ("unlock-wrong", 8), ("unlock-still-locked", 9), ("unlock-timeout", 19),
                       ("unlock-open", 0), ("unlock-unavailable", 9), ("unlock-restricted", 9),
                       ("unlock-gui", 0), ("unlock-gui-cancel", 7)]:
        run(binary, mode, code)
    rejected = subprocess.run([binary, "pipe"], start_new_session=True, input=sample + b"\n")
    assert rejected.returncode == 5
    rejected = subprocess.run([binary, "owner"], start_new_session=True, input=b"fixture-owner\n")
    assert rejected.returncode == 5
    rejected = subprocess.run([binary, "mfa"], start_new_session=True, input=b"012345\n")
    assert rejected.returncode == 5
    rejected = subprocess.run([binary, "unlock"], start_new_session=True, input=b"y\nfixture-keychain\n")
    assert rejected.returncode == 9
    print("PASS: login Keychain unlock, private terminal entry, cancellation, timeout, echo restoration and pipe rejection")
