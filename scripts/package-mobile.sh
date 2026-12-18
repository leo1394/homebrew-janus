#!/bin/bash
set -euo pipefail
VERSION=${1:?mobile version required}
SIGNER=${2:--}
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 1
WORKER=build/mobile/worker-linux-arm64
DIGEST=$(shasum -a 256 "$WORKER" | awk '{print $1}')
MODULE=github.com/leo1394/homebrew-janus/internal
SIGN_FLAGS=(--force --sign "$SIGNER" --options runtime --identifier com.janus.ai.confidential.cli.mobile)
if [[ "$SIGNER" != - ]]; then SIGN_FLAGS+=(--timestamp); fi
mkdir -p dist
for ARCH in arm64 x86_64; do
    CPU=$ARCH
    if [[ "$CPU" = x86_64 ]]; then CPU=amd64; fi
    ROOT="build/mobile/$ARCH"
    mkdir -p "$ROOT/bin" "$ROOT/resources/sqlite"
    cp "$WORKER" "$ROOT/resources/sqlite/worker-linux-arm64"
    GOOS=darwin GOARCH="$CPU" CGO_ENABLED=0 "${GO:-go}" build -trimpath \
        -ldflags "-s -w -X $MODULE/metadata.Version=$VERSION -X $MODULE/mobilesqlite.WorkerSHA256=$DIGEST" \
        -o "$ROOT/bin/janus-mobile" ./cmd/janus-mobile
    codesign "${SIGN_FLAGS[@]}" "$ROOT/bin/janus-mobile"
    codesign --verify --strict "$ROOT/bin/janus-mobile"
    [[ "$(lipo -archs "$ROOT/bin/janus-mobile")" = "$ARCH" ]]
    ASSET="janus-mobile_${VERSION}_darwin_${ARCH}.tar.gz"
    COPYFILE_DISABLE=1 tar -czf "dist/$ASSET" -C "$ROOT" bin/janus-mobile resources/sqlite/worker-linux-arm64
    (cd dist && shasum -a 256 "$ASSET" > "$ASSET.sha256")
done
