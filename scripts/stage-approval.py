#!/usr/bin/env python3
"""Check Janus approval plugins and Ubuntu bundles before native publication."""
import hashlib
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tarfile


def check_linux(archive, plugin, arch, version):
    machine = {"arm64": 183, "x86_64": 62}[arch]
    with tarfile.open(archive, "r:gz") as tar:
        for name in ("janus", "janus-approval", "janus-approval-core", "install.sh"):
            member = tar.getmember(name)
            if not member.isfile():
                raise ValueError(f"invalid Ubuntu member: {name}")
            data = tar.extractfile(member).read()
            if name == "install.sh":
                if f"approval {version} 1".encode() not in data or b"@PAYLOAD_SHA256@" in data:
                    raise ValueError("Ubuntu installer version or payload mismatch")
                continue
            if data[:6] != b"\x7fELF\x02\x01" or int.from_bytes(data[18:20], "little") != machine:
                raise ValueError(f"wrong Ubuntu architecture: {name}")
            if name != "janus-approval-core" and version.encode() + b"\0" not in data:
                raise ValueError(f"wrong Ubuntu version: {name}")
            if name == "janus-approval" and data != plugin:
                raise ValueError("Ubuntu plugin differs from standalone asset")
            if name == "janus" and hashlib.sha256(plugin).hexdigest().encode() not in data:
                raise ValueError("Ubuntu CLI missing offline plugin digest")


def stage_approval(dest, bundle, version):
    if version != Path("VERSION.txt").read_text().strip():
        raise ValueError("approval version differs from Core")
    for arch in ("arm64", "x86_64"):
        mac = Path("dist") / f"janus-approval_{version}_darwin_{arch}"
        linux = Path("dist") / f"janus-approval_{version}_linux_{arch}"
        archive = Path("dist") / f"janus_{version}_linux_{arch}.tar.gz"
        subprocess.run(["codesign", "--verify", "--strict", "-R=identifier \"com.janus.ai.approval.agent\"", mac], check=True)
        if subprocess.check_output(["lipo", "-archs", mac], text=True).strip() != arch:
            raise ValueError("wrong approval architecture")
        if version.encode() + b"\0" not in mac.read_bytes():
            raise ValueError("wrong approval version")
        if arch == platform.machine() and subprocess.check_output([mac, "--plugin-info"], text=True).strip() != f"approval {version} 1":
            raise ValueError("approval handshake mismatch")
        check_linux(archive, linux.read_bytes(), arch, version)
        shutil.copy2(mac, bundle / mac.name)
        for asset in (mac, linux, archive):
            shutil.copy2(asset, dest / asset.name)


if __name__ == "__main__":
    stage_approval(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3])
