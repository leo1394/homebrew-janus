#!/usr/bin/env python3
"""Exercise tap publication and retry without GitHub credentials or network."""
import base64
from contextlib import redirect_stdout
import io
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


sync = runpy.run_path(str(Path(__file__).with_name("sync-homebrew-tap.py")))["sync"]
config = sync.__globals__
formula = config["FORMULA"]
current = (config["ROOT"] / formula).read_bytes()
version = config["version"](current)
previous = current.replace(f'version "{version}"'.encode(), b'version "0.0.1"')
endpoint = f'repos/{config["TAP"]}/contents/{formula}'


def item(data):
    return {"type": "file", "path": formula, "sha": "original", "encoding": "base64",
            "content": base64.b64encode(data).decode()}


class SyncTests(unittest.TestCase):
    def setUp(self):
        # Production VERSION.txt moves ahead of the Formula until notarization.
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        (root / "scripts").mkdir()
        (root / "scripts/native-assets.json").write_bytes((config["ROOT"] / "scripts/native-assets.json").read_bytes())
        (root / "VERSION.txt").write_text(version + "\n")
        (root / formula).parent.mkdir()
        (root / formula).write_bytes(current)
        fixture = patch.dict(config, ROOT=root)
        fixture.start()
        self.addCleanup(fixture.stop)
        self.old = previous
        self.writes = []
        self.draft = False

    def api(self, url, payload=None):
        if payload:
            self.assertEqual(url, endpoint)
            self.assertEqual(payload["sha"], "original")
            self.assertEqual(base64.b64decode(payload["content"]), current)
            self.writes.append(payload)
            self.old = current
            return {"commit": {"sha": "updated", "html_url": "fixture"}}
        if url.endswith("/releases/latest"):
            return {"tag_name": "v" + version, "draft": self.draft, "prerelease": False}
        if url in (endpoint, endpoint + "?ref=updated"):
            return item(self.old)
        if url.endswith("?ref=v" + version):
            return item(current)
        if url.endswith("?ref=v0.0.1"):
            return item(previous)
        self.fail(url)

    def test_dry_run_apply_and_retry(self):
        with patch.dict(config, api=self.api), redirect_stdout(io.StringIO()):
            sync(False)
            self.assertFalse(self.writes)
            sync(True)
            sync(True)
            self.assertEqual(len(self.writes), 1)

    def test_refuse_overwrite_or_downgrade(self):
        for old in (previous + b"# independent edit", current + b"# changed", b'  version "999.0.0"'):
            self.old = old
            with patch.dict(config, api=self.api), self.assertRaises(ValueError):
                sync(True)
        self.assertFalse(self.writes)

    def test_refuse_unprepared_formula(self):
        (config["ROOT"] / "VERSION.txt").write_text("999.0.0")
        with patch.dict(config, api=self.api), self.assertRaisesRegex(ValueError, "VERSION.txt"):
            sync(True)
        self.assertFalse(self.writes)

    def test_refuse_draft(self):
        self.draft = True
        with patch.dict(config, api=self.api), self.assertRaises(ValueError):
            sync(True)
        self.assertFalse(self.writes)


if __name__ == "__main__":
    unittest.main()
