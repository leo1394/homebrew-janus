#!/bin/bash
set -euo pipefail
identity=$1
flags="-X github.com/leo1394/homebrew-janus/internal/metadata.Version=$2 -X github.com/leo1394/homebrew-janus/internal/metadata.Date=$3"
base=${APPROVAL_BUILD_DIR:-build/approval-plugin}
sign(){
    codesign --force --sign "$identity" --options runtime --identifier "$1" "$2"
    codesign --verify --strict "$2"
}
for platform in ${APPROVAL_PLATFORMS:-mac ubuntu}; do
    [[ $platform == mac || $platform == ubuntu ]]
    out=$base/$platform
    mkdir -p "$out"
    if [[ $platform == mac ]]; then
        export GOOS=darwin GOARCH=$("$GO" env GOHOSTARCH) CGO_ENABLED=1
    else
        export GOOS=linux GOARCH=${LINUX_ARCH:-amd64} CGO_ENABLED=0
    fi
    "$GO" build -trimpath -ldflags "-s -w $flags" -o "$out/.plugin" ./cmd/janus-approval
    if [[ $platform == mac ]]; then sign com.janus.ai.approval.agent "$out/.plugin"; fi
    mv "$out/.plugin" "$out/janus-approval"
    digest=$(shasum -a 256 "$out/janus-approval" | awk '{print $1}')
    "$GO" build -trimpath -ldflags "-s -w $flags -X github.com/leo1394/homebrew-janus/internal/approvalplugin.OfflineSHA256=$digest" -o "$out/.cli" ./cmd/janus
    mv "$out/.cli" "$out/janus"
    if [[ $platform == mac ]]; then
        sign com.janus.ai.confidential.cli "$out/janus"
        cp build/libexec/janus-keychain "$out/"
        sed "s/@CORE_VERSION@/$2/g" deploy/approval/macos/migrate-plugin.sh > "$out/install.sh"
        files=(janus-keychain)
    else
        "$GO" build -trimpath -ldflags "-s -w $flags" -o "$out/janus-approval-core" ./cmd/janus-approval-core
        files=(janus-approval-core janus-approval.service janus-approval-core.service janus-approval.socket)
        cp deploy/approval/janus-approval{,-core}.service deploy/approval/janus-approval.socket "$out/"
        digest=$(cd "$out" && shasum -a 256 janus janus-approval "${files[@]}" | shasum -a 256 | cut -d' ' -f1)
        pair=$(cd "$out" && shasum -a 256 janus janus-approval | shasum -a 256 | cut -d' ' -f1)
        {
            echo '#!/bin/bash'
            echo 'if [[ ${1:-} == --check || ${1:-} == --install ]]; then'
            sed "s/@PAYLOAD_SHA256@/$digest/;s/@CORE_VERSION@/$2/g" deploy/approval/migrate-plugin.sh
            echo 'exit'
            echo 'fi'
            sed "s/^BUNDLED=.*/BUNDLED=$pair/" install.sh
        } > "$out/install.sh"
    fi
    (cd "$out" && shasum -a 256 janus janus-approval "${files[@]}" install.sh > checksums)
done
