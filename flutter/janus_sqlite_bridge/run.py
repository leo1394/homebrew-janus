#!/usr/bin/env python3
"""Run from the app project. Relay the VM URI only over an owner-only socket."""
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import threading
import urllib.parse


def main(device, app, mode="run"):
    os.umask(0o077)
    key = hashlib.sha256((device + "\0" + app).encode()).hexdigest()[:24]
    base = Path("/private/tmp") / ("janus-vm-" + str(os.getuid()))
    base.mkdir(mode=0o700, exist_ok=True)
    if base.is_symlink() or base.stat().st_uid != os.getuid() or base.stat().st_mode & 0o077:
        raise SystemExit("Unsafe VM relay directory")
    endpoint = base / key
    server = socket.socket(socket.AF_UNIX)
    server.bind(str(endpoint))
    server.listen(2)
    service = None

    def relay():
        while True:
            conn, _ = server.accept()
            with conn:
                if service:
                    try:
                        conn.sendall(service.encode())
                    except OSError:
                        pass

    threading.Thread(target=relay, daemon=True).start()
    try:
        command = ["flutter", mode, "--machine", "-d", device]
        command.extend(["--app-id", app] if mode == "attach" else ["--debug", "--no-pub"])
        with subprocess.Popen(command,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              text=True) as process:
            try:
                for line in process.stdout:
                    try:
                        events = json.loads(line)
                    except ValueError:
                        continue
                    if not isinstance(events, list):
                        continue
                    for event in events:
                        if not isinstance(event, dict):
                            continue
                        params = event.get("params", {})
                        if event.get("event") == "app.debugPort":
                            uri = params.get("wsUri", "")
                            parsed = urllib.parse.urlparse(uri)
                            if parsed.scheme == "ws" and parsed.hostname in ("127.0.0.1", "::1"):
                                service = uri
                                print("Janus VM ready", flush=True)
                        elif event.get("event") == "app.stop":
                            service = None
                        elif event.get("event") == "app.log" and params.get("error"):
                            print("Flutter reported an application error", flush=True)
            finally:
                if process.poll() is None:
                    process.terminate()
            if process.wait():
                raise SystemExit("Flutter stopped. Check the debug build and device.")
    finally:
        endpoint.unlink(missing_ok=True)


if __name__ == "__main__":
    if len(sys.argv) not in (3, 4) or len(sys.argv) == 4 and sys.argv[3] != "attach":
        raise SystemExit("Usage: run.py DEVICE_SERIAL APP_ID [attach]")
    main(*sys.argv[1:])
