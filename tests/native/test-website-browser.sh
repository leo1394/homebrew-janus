#!/bin/bash
# A signed Janus identity launched outside a browser cannot receive a website password.
set -euo pipefail
IDENTITY=${1:?Usage: test-website-browser.sh CODE_SIGN_IDENTITY}
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/janus-website-caller.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
cat > "$WORK/main.swift" <<'SWIFT'
import Foundation
let process = Process()
process.executableURL = URL(fileURLWithPath: CommandLine.arguments[1])
process.arguments = ["--database-credential"]
let input = Pipe(), output = Pipe()
process.standardInput = input; process.standardOutput = output
try process.run()
let request = ["accountId":"account:00000000000000000000000000000000", "host":"example.com", "user":"synthetic@example.com", "port":"443", "provider":"website", "operation":"read", "websiteOrigin":"https://example.com", "browser":"Chrome"]
input.fileHandleForWriting.write(try JSONSerialization.data(withJSONObject: request))
try input.fileHandleForWriting.close()
let result = output.fileHandleForReading.readDataToEndOfFile()
process.waitUntilExit()
if !result.isEmpty { exit(99) }
exit(process.terminationStatus)
SWIFT
swiftc "$WORK/main.swift" -module-cache-path "$ROOT/build/module-cache" -o "$WORK/caller"
codesign --force --sign "$IDENTITY" --options runtime --identifier com.janus.ai.confidential.cli "$WORK/caller"
if JANUS_TRACE=1 "$WORK/caller" "$ROOT/build/libexec/janus-keychain" > "$WORK/stdout" 2> "$WORK/stderr"; then
    echo 'FAIL: non-browser caller accepted' >&2; exit 1
fi
[ ! -s "$WORK/stdout" ]
grep -q 'database credential operation failed' "$WORK/stderr"
if grep -Eq 'keychain_open_start|authentication_submitted|credential_delivery' "$WORK/stderr"; then
    echo 'FAIL: browser impersonation reached credentials or UI' >&2; exit 1
fi
echo 'PASS: non-browser website caller denied before Keychain/UI; no credential output'

# Exercise the actual production requirement against an installed browser too;
# a negative-only test would miss an accidentally reject-all requirement.
if [ -d "/Applications/Google Chrome.app" ]; then
    python3 - "$ROOT/native/DatabaseCredential.swift" "$WORK/main.swift" <<'PYTEST'
import sys
source = open(sys.argv[1]).read().split('func websiteBrowserRequirement(', 1)[1]
with open(sys.argv[2], 'w') as out:
    out.write('import Foundation\nimport Security\nfunc checked(_ status: OSStatus) throws { if status != errSecSuccess { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) } }\n')
    out.write('func websiteBrowserRequirement(' + source)
    out.write('\nvar code: SecStaticCode?\ntry checked(SecStaticCodeCreateWithPath(URL(fileURLWithPath: "/Applications/Google Chrome.app") as CFURL, [], &code))\ntry checked(SecStaticCodeCheckValidity(code!, [], websiteBrowserRequirement("Chrome")))\n')
PYTEST
    swiftc "$WORK/main.swift" -module-cache-path "$ROOT/build/module-cache" -o "$WORK/requirement" -framework Security
    "$WORK/requirement"
    echo 'PASS: installed Chrome matches the production browser requirement'
fi
