#!/bin/bash
# Independent service artifacts. Publishing and macOS notarization are separate steps.
set -euo pipefail
identity=${1:--}
version=$2
date=$3
ldflags="-s -w -X github.com/leo1394/homebrew-janus/internal/metadata.Version=$version -X github.com/leo1394/homebrew-janus/internal/metadata.Date=$date"
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
mkdir -p dist
for os in darwin linux; do
    for cpu in arm64 amd64; do
        arch=$cpu
        if [[ $cpu == amd64 ]]; then arch=x86_64; fi
        name=janus-approval_${version}_${os}_${arch}
        GOOS=$os GOARCH=$cpu CGO_ENABLED=0 "${GO:-go}" build -trimpath -ldflags "$ldflags" -o "dist/.$name" ./cmd/janus-approval
        if [[ $os == darwin ]]; then
            flags=(--force --sign "$identity" --options runtime --identifier com.janus.ai.approval.agent)
            if [[ $identity != - ]]; then flags+=(--timestamp); fi
            codesign "${flags[@]}" "dist/.$name"
            codesign --verify --strict "dist/.$name"
        fi
        mv "dist/.$name" "dist/$name"
        (cd dist && shasum -a 256 "$name" > "$name.sha256")
        if [[ $os == linux ]]; then
            LINUX_ARCH=$cpu APPROVAL_PLATFORMS=ubuntu bash scripts/package-approval.sh "$identity" "$version" "$date"
            out=build/approval-plugin/ubuntu
            cmp "$out/janus-approval" "dist/$name"
            archive=janus_${version}_linux_${arch}.tar.gz
            COPYFILE_DISABLE=1 tar -czf "dist/$archive" -C "$out" janus janus-approval janus-approval-core janus-approval.service janus-approval-core.service janus-approval.socket checksums install.sh
            (cd dist && shasum -a 256 "$archive" > "$archive.sha256")
        fi
    done
done
