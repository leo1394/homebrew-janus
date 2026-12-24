#!/usr/bin/env python3
"""Exercise only the isolated staging function with a synthetic Janus executable."""
from pathlib import Path
import hashlib
import os
import subprocess
import tempfile

root = Path(__file__).resolve().parents[1]
text = (root / 'install.sh').read_text()
function = text[text.index('install_linux()'):text.index('BUNDLED=""')]
with tempfile.TemporaryDirectory(prefix='janus-linux-install-') as tmp:
    directory = Path(tmp)
    payload = directory / 'release folder'
    payload.mkdir()
    marker = directory / 'activated'
    cli = payload / 'janus'
    plugin = payload / 'janus-approval'
    cli.write_text('#!/bin/bash\n[[ $1 == __ssh-install && -f janus-approval ]] || exit 2\ntouch "$JANUS_TEST_MARKER"\n')
    plugin.write_bytes(b'fixture')

    def manifest():
        lines = ''.join(f'{hashlib.sha256(f.read_bytes()).hexdigest()}  {f.name}\n' for f in [cli, plugin])
        (payload / 'checksums').write_text(lines)
        return hashlib.sha256(lines.encode()).hexdigest()

    digest = manifest()

    def run(success):
        marker.unlink(missing_ok=True)
        code = function.replace('/var/tmp/janus-install.', '"$TEST_TMP"/janus-install.')
        result = subprocess.run(['/bin/bash', '-c', code+'\ninstall_linux "$@"', 'install', str(payload), '', digest],
                                env=dict(os.environ, TEST_TMP=tmp, JANUS_TEST_MARKER=str(marker)),
                                capture_output=True, text=True)
        assert marker.exists() == success and (result.returncode == 0) == success, result
        assert not list(directory.glob('janus-install.*'))

    run(True)
    plugin.write_bytes(b'changed')
    run(False)
    manifest()
    run(False)
    cli.unlink()
    cli.symlink_to(plugin)
    run(False)
    print('Linux installation staging, modified payload, substituted checksums and symlink refusal: PASS')
