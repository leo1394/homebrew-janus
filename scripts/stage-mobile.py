#!/usr/bin/env python3
"""Stage plugin assets for the shared native publisher, outside the Core payload."""
import hashlib
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile


def stage_mobile(source, dest, bundle, version, production=True):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise ValueError("invalid plugin version")
    result = []
    for arch in ("arm64", "x86_64"):
        archive = source / "dist" / f"janus-mobile_{version}_darwin_{arch}.tar.gz"
        product = source / "build/mobile" / arch
        executable = product / "bin/janus-mobile"
        subprocess.run(["codesign", "--verify", "--strict", executable], check=True)
        if subprocess.check_output(["lipo", "-archs", executable], text=True).strip() != arch:
            raise ValueError("wrong plugin architecture")
        if version.encode() + b"\0" not in executable.read_bytes():
            raise ValueError("wrong mobile plugin version")
        if production:
            info = subprocess.check_output(["codesign", "-dv", "--verbose=4", executable], stderr=subprocess.STDOUT, text=True)
            core = subprocess.check_output(["codesign", "-dv", "--verbose=4", source / "build/bin/janus"], stderr=subprocess.STDOUT, text=True)
            team = re.search(r"^TeamIdentifier=([A-Z0-9]{10})$", core, re.M)
            if not team or team[0] not in info.splitlines() or "Timestamp=" not in info or "runtime" not in info or "Identifier=com.janus.ai.confidential.cli.mobile" not in info.splitlines():
                raise ValueError("plugin release signature mismatch")
        with tarfile.open(archive, "r:gz") as tar:
            if tar.getnames() != ["bin/janus-mobile", "resources/sqlite/worker-linux-arm64"]:
                raise ValueError("invalid plugin file list")
            for member in tar.getmembers():
                if not member.isfile() or hashlib.sha256(tar.extractfile(member).read()).digest() != hashlib.sha256((product / member.name).read_bytes()).digest():
                    raise ValueError("plugin package differs from signed build")
        # The Android ELF is data to macOS. Only submit the Mach-O to Apple.
        shutil.copy2(executable, bundle / f"janus-mobile-{arch}")
        shutil.copy2(archive, dest / archive.name)
        result.append(archive.name)
    return result


if __name__ == "__main__":
    for name in stage_mobile(Path.cwd(), Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]):
        print(name)
