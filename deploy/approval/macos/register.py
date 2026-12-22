"""Install the signed-in user's Mac notification verifier. No credentials in the plist."""
import argparse
import ipaddress
import json
import os
import plistlib
import re
import shutil
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument("--build", type=Path, required=True)
parser.add_argument("--host", required=True)
parser.add_argument("--domain", required=True)
parser.add_argument("--local", required=True)
parser.add_argument("--phone", required=True)
args = parser.parse_args()
os.umask(0o077)
root = Path.home() / "Library/Application Support/JanusApproval"
label = "com.janus.ai.approval.dev.agent"
plist = Path.home() / "Library/LaunchAgents" / (label + ".plist")
tail = ipaddress.ip_network("100.64.0.0/10")
if os.getuid() == 0 or root.is_symlink() or root.stat().st_uid != os.getuid() or root.stat().st_mode & 0o077:
    raise SystemExit("Run as the owner of a private JanusApproval directory")
if not re.fullmatch(r"[A-Za-z0-9._-]{1,128}", args.host) or not re.fullmatch(r"[a-z0-9.-]+[.]ts[.]net", args.domain):
    raise SystemExit("Check the Mac name and certificate domain")
if args.local == args.phone or any(ipaddress.ip_address(ip) not in tail for ip in [args.local, args.phone]):
    raise SystemExit("Expected distinct Tailscale addresses")
for name in ["server.key", "server.crt", "JanusSigner", "apns-id"]:
    if not (root / name).is_file():
        raise SystemExit("Finish TLS and Keychain setup first")
targets = ["janus", "janus-approval"]
if plist.exists() or any((root / name).exists() for name in targets + ["config.json"]):
    raise SystemExit("Existing installation found. No files replaced.")
for name in targets:
    with (args.build / name).open("rb") as source, (root / name).open("xb") as output:
        shutil.copyfileobj(source, output)
    (root / name).chmod(0o700)
with (root / "config.json").open("x") as config:
    json.dump(dict(Host=args.host, Domain=args.domain, Listen=args.local + ":28443", PhoneIP=args.phone), config)
plist.parent.mkdir(exist_ok=True)
with plist.open("xb") as output:
    plistlib.dump(dict(Label=label, ProgramArguments=[str(root / "janus-approval"), "serve"],
                       RunAtLoad=True, KeepAlive=True, ThrottleInterval=30, Umask=0o077,
                       StandardErrorPath=str(root / "agent.log")), output)
print("Mac LaunchAgent installed")
