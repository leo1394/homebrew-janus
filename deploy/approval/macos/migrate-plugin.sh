#!/bin/bash
# One-time migration of a running, signed LaunchAgent. Preserve its path and state.
set -Eeuo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
umask 077
cd "$(dirname "$0")"
d="$HOME/Library/Application Support/JanusApproval"
uid=$(id -u)
label=gui/$uid/com.janus.ai.approval.dev.agent
[[ $uid != 0 && $(uname) == Darwin && $(stat -f %u /dev/console) == "$uid" ]]
[[ -d $d && ! -L $d && -S $d/transport.sock && -f $d/transport.lock ]]
[[ ! -L $d/bin && ! -L $d/libexec ]]
agent=$d/libexec/janus-approval
if [[ -f $d/janus-approval ]]; then agent=$d/janus-approval; fi
[[ -f $agent && ! -L $agent && ! -e $agent.plugin && ! -e $agent.legacy ]]
launchctl print "$label" | grep -F "program = $agent" >/dev/null
shasum -a 256 -c checksums
verify(){
    codesign --verify --strict -R="anchor apple generic and certificate leaf[subject.OU] = \"9DL29GTL2M\" and identifier \"$2\"" "$1"
}
verify janus com.janus.ai.confidential.cli
verify janus-keychain com.janus.ai.confidential.cli.keychain
verify janus-approval com.janus.ai.approval.agent
[[ $(./janus-approval --plugin-info) == "approval @CORE_VERSION@ 1" ]]
snapshot(){
    for f in "$d/config.json" "$d"/paired-* "$d"/push-* "$d/relay-identity" "/private/etc/janus-transport/$uid.json"; do
        if [[ -f $f ]]; then shasum -a 256 "$f" || return 1; fi
    done
}
before=$("$d/janus" approval transport show)
state=$(snapshot)
[[ $before != *"Pairing: required"* ]]
if [[ ${1:-} == --check ]]; then echo "Migration preflight OK"; exit 0; fi
[[ ${1:-} == --install ]]
backup=$(mktemp -d "$d/plugin-backup.XXXXXXXX")
cp -p "$d/janus" "$backup/janus"
if [[ -L $d/janus ]]; then
    [[ $(readlink "$d/janus") == bin/janus ]]
    cp -p "$d/libexec/janus-keychain" "$backup/janus-keychain"
else
    [[ ! -e $d/bin/janus && ! -e $d/libexec/janus-keychain ]]
fi
mkdir -p "$d/bin" "$d/libexec"
replace(){
    install -m 0700 "$1" "$backup/.next"
    mv -f "$backup/.next" "$2"
}
activated=no
recover(){
    trap - ERR INT TERM
    echo "Migration failed at line $1. Restoring previous installation."
    if [[ $activated == yes ]]; then
        replace "$agent.legacy" "$agent"
        mv "$agent.plugin" "$backup/failed.plugin"
        launchctl kickstart -k "$label"
    fi
    if [[ -f $backup/janus-keychain ]]; then
        replace "$backup/janus-keychain" "$d/libexec/janus-keychain"
        replace "$backup/janus" "$d/bin/janus"
    else
        replace "$backup/janus" "$d/janus"
        for f in "$d/bin/janus" "$d/libexec/janus-keychain"; do
            if [[ -f $f ]]; then mv "$f" "$backup/failed.${f##*/}"; fi
        done
    fi
    exit 1
}
trap 'recover $LINENO' ERR INT TERM
replace janus-keychain "$d/libexec/janus-keychain"
replace janus "$d/bin/janus"
if [[ ! -L $d/janus ]]; then
    ln -s bin/janus "$backup/link"
    mv -f "$backup/link" "$d/janus"
fi
"$d/janus" plugin install remote-approval --file "$PWD/janus-approval"
activated=yes
"$d/janus" plugin info remote-approval | grep 'protocol 1  running'
after=$("$d/janus" approval transport show)
[[ $before == "$after" && $state == "$(snapshot)" ]]
trap - ERR INT TERM
printf '%s\n' "$after" | grep -E '^(Transport|Configuration|Push provider|Pairing):'
echo "Migration OK - pairing and configuration unchanged"
