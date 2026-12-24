"""Exercise the production terminal reader without SSH, databases or Keychain."""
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

func localized(_ english: String, _ chinese: String) -> String { english }
let mode = CommandLine.arguments[1]
var original = termios()
let terminal = tcgetattr(2, &original) == 0
func finish(_ code: Int32) -> Never {
    var restored = termios()
    if terminal {
        guard tcgetattr(2, &restored) == 0,
              memcmp(&original, &restored, MemoryLayout<termios>.size) == 0 else { exit(12) }
    }
    exit(code)
}
let tty = CredentialTerminal(parent: getppid(), timeout: mode == "timeout" ? 0.4 : 5)
do {
    if mode == "trust" {
        guard try tty.choice("SHA256:example\u{1B}[2J", allowed: ["yes"]) == "yes" else { finish(10) }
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
        os.execl(binary, binary, mode)
    transcript = bytearray()
    deadline = time.monotonic() + 8

    def until(marker):
        while marker not in transcript:
            assert time.monotonic() < deadline, mode
            if select.select([master], [], [], 0.1)[0]:
                transcript.extend(os.read(master, 4096))
        assert not termios.tcgetattr(slave)[3] & termios.ECHO, mode

    try:
        if mode == "trust":
            until(b"Type yes")
            os.write(master, b"yes\n")
        else:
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
                os.write(master, (sample if mode == "match" else b"different") + b"\n")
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
    main.write_text(fixture)
    binary = os.path.join(work, "test")
    subprocess.run(["swiftc", "-module-cache-path", root / "build/module-cache",
                    root / "native/CredentialInput.swift", main, "-o", binary], check=True)
    for mode, code in [("match", 0), ("mismatch", 3), ("control", 2), ("signal", 2),
                       ("timeout", 4), ("empty", 2), ("oversize", 6), ("trust", 0)]:
        run(binary, mode, code)
    rejected = subprocess.run([binary, "pipe"], start_new_session=True, input=sample + b"\n")
    assert rejected.returncode == 5
    print("PASS: private terminal entry, confirmation, cancellation, timeout, echo restoration and pipe rejection")
