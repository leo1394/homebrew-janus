#!/usr/bin/env python3
"""Publish just the released Formula to the lightweight tap. Safe to retry."""
import argparse
import base64
import json
from pathlib import Path
import re
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[1]
SOURCE = "leo1394/homebrew-janus"
TAP = "leo1394/homebrew-tap"
FORMULA = "Formula/janus.rb"


def api(endpoint, payload=None):
    cmd = ["gh", "api", endpoint]
    if payload is not None:
        cmd += ["--method", "PUT", "--input", "-"]
    result = subprocess.run(cmd, input=json.dumps(payload) if payload else None,
                            stdout=subprocess.PIPE, text=True, check=True, timeout=60)
    return json.loads(result.stdout)


def version(content):
    values = re.findall(rb'^  version "([0-9]+\.[0-9]+\.[0-9]+)"$', content, re.M)
    if len(values) != 1:
        raise ValueError("expected exactly one stable Formula version")
    return values[0].decode()


def formula_bytes(item):
    if item.get("path") != FORMULA or item.get("type") != "file" or item.get("encoding") != "base64":
        raise ValueError("unexpected Formula response")
    return base64.b64decode(item["content"].replace("\n", ""), validate=True)


def sync(apply):
    plan = json.loads((ROOT / "scripts/native-assets.json").read_text())
    if plan.get("homebrew_tap") != TAP:
        raise ValueError("unexpected destination tap")
    content = (ROOT / FORMULA).read_bytes()
    target = version(content)
    tag = "v" + target
    if (ROOT / "VERSION.txt").read_text().strip() != target:
        raise ValueError("Formula version differs from VERSION.txt")
    release = api(f"repos/{SOURCE}/releases/latest")
    if release["tag_name"] != tag or release["draft"] or release["prerelease"]:
        raise ValueError("expected the latest public stable release " + tag)
    source = f"repos/{SOURCE}/contents/{FORMULA}"
    if formula_bytes(api(f"{source}?ref={tag}")) != content:
        raise ValueError("local Formula differs from the published tag")
    endpoint = f"repos/{TAP}/contents/{FORMULA}"
    current = api(endpoint)
    old = formula_bytes(current)
    if old == content:
        print(f"{TAP} already matches {tag}")
        return
    previous = version(old)
    if tuple(map(int, previous.split("."))) >= tuple(map(int, target.split("."))):
        raise ValueError("refusing a downgrade or same-version replacement")
    if formula_bytes(api(f"{source}?ref=v{previous}")) != old:
        raise ValueError("tap contains independent changes, review before publishing")
    print(f"{TAP}/{FORMULA} v{previous} -> {tag}")
    if not apply:
        return
    # The expected blob SHA protects against concurrent edits to the Formula.
    result = api(endpoint, {"message": f"Update Janus to {target}", "sha": current["sha"],
                            "content": base64.b64encode(content).decode()})
    if formula_bytes(api(endpoint + "?ref=" + result["commit"]["sha"])) != content:
        raise ValueError("tap readback differs from the public release")
    print("Verified", result["commit"]["html_url"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="update the tap after release verification")
    try:
        sync(parser.parse_args().apply)
    except (ValueError, KeyError, OSError, subprocess.SubprocessError) as error:
        sys.exit(f"Tap sync failed: {error}")
