#!/bin/bash
# Fresh signed, per-user installation. Never replace a private or dual installation.
set -Eeuo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
umask 077
cd "$(dirname "$0")"
dir="$HOME/Library/Application Support/JanusApproval"
label=com.janus.ai.approval.dev.agent
plist="$HOME/Library/LaunchAgents/$label.plist"
uid=$(id -u)
[[ $uid != 0 && $(uname -s) == Darwin && $(stat -f %u /dev/console) == "$uid" ]]
for file in "$dir" "$plist" "/private/etc/janus-transport/$uid.json"; do
    [[ ! -e $file && ! -L $file ]] || { echo "Existing Janus approval installation detected"; exit 1; }
done
shasum -a 256 -c gateway.sha256
for name in janus janus-keychain janus-approval; do
    codesign --verify --strict -R='anchor apple generic and certificate leaf[subject.OU] = "9DL29GTL2M"' "$name"
done
if [[ $1 == --check ]]; then echo "Runner preflight OK"; exit 0; fi
[[ $1 == --install ]]
mkdir -p "$HOME/Library/LaunchAgents"
mkdir "$dir"
mkdir "$dir/bin" "$dir/libexec"
install -m 0700 janus "$dir/bin/janus"
install -m 0700 janus-keychain "$dir/libexec/"
ln -s bin/janus "$dir/janus"
host=$(scutil --get LocalHostName || hostname -s)
[[ $host =~ ^[A-Za-z0-9._-]{1,128}$ ]]
printf '{"Host":"%s","PhoneIP":"gateway"}\n' "$host" > "$dir/config.json"
"$dir/janus" plugin install remote-approval --file "$PWD/janus-approval"
"$dir/janus" approval transport show
echo "Runner installed"
