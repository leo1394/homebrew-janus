#!/bin/bash
# One-time conversion of an existing paired Ubuntu service.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
trap 'echo "Migration preflight failed at line $LINENO. No service changes."' ERR
cd "$(dirname "$0")"
[[ $(uname -s) == Linux ]]
agent=janus-approval
core=janus-approval-core
state=/var/lib/$agent
db=/var/lib/$core
etc=/etc/$agent
units=/etc/systemd/system
lib=/usr/local/libexec
cli=/usr/local/bin/janus
files=(janus "$agent" "$core" "$agent.service" "$core.service" "$agent.socket")
verify_payload(){
    [[ $(cd "$1" && sha256sum "${files[@]}" | sha256sum | cut -d' ' -f1) == '@PAYLOAD_SHA256@' ]] ||
        { echo "Payload digest mismatch"; exit 1; }
}
verify_payload .
sha256sum -c checksums
systemctl is-active --quiet "$agent.service"
systemctl is-active --quiet "$agent.socket"
[[ -f $lib/$agent && ! -e $lib/$agent.plugin && ! -e $lib/$core && ! -e $units/$core.service ]]
[[ $(systemctl show -p FragmentPath --value "$agent.service") == "$units/$agent.service" ]]
if [[ $EUID != 0 ]]; then [[ $(./janus-approval --plugin-info) == "approval @CORE_VERSION@ 1" ]]; fi
if [[ ${1:-} == --check ]]; then echo "Migration preflight OK"; exit 0; fi
[[ ${1:-} == --install && $EUID == 0 ]]
[[ ! -e $db && ! -e $units/$core.service.d && ! -e $etc/trusted-phone ]]
[[ -f $state/transport.lock && ! -L $state/transport.lock ]]
# Older hosts may keep the device registry one level below the state directory.
mapfile -d '' -t registries < <(find "$state" -maxdepth 2 -type f -name devices.json -user "$agent" -links 1 -print0)
[[ ${#registries[@]} == 1 ]] || { echo "Expected one existing device registry, found ${#registries[@]}"; exit 1; }
registry=${registries[0]}
echo "Existing registry located at ${registry#"$state/"}"
backup=$(mktemp -d /var/backups/janus-approval.XXXXXXXX)
stage=$backup/package
mkdir "$stage"
for f in "${files[@]}"; do install -m 0600 "$f" "$stage/$f"; done
verify_payload "$stage"
exec 9<"$state/transport.lock"
flock -n 9 || { echo "Busy - no change"; exit 1; }
before=$("$cli" approval transport show)
[[ $before != *"Pairing: required"* ]]
snapshot(){
    for f in "$etc/config.json" /etc/janus-transport/host.json "$state"/paired-* "$state"/push-* "$state/relay-identity"; do
        if [[ -f $f && ! -L $f ]]; then sha256sum "$f" || return 1; fi
    done
}
initial=$(snapshot)
# Confirm the existing phone using the separately provisioned public key.
python3 -I - "$backup/phone" <<'PY'
import base64,json,sys
from pathlib import Path
cfg=json.loads(Path('/etc/janus-approval/config.json').read_bytes())
key=base64.b64decode(cfg.get("Phone",""),validate=True)
p=Path('/var/lib/janus-approval/paired-phone')
if p.is_symlink(): sys.exit("Unsafe registration path")
phone=p.read_bytes() if p.exists() else key
admin=Path('/etc/janus-relay/admin.pub')
if not key and not admin.is_file(): sys.exit("Independent trust anchor required")
if len(phone)!=65 or phone[0]!=4 or (key and phone!=key) or (admin.is_file() and admin.read_bytes()!=phone):
    sys.exit("Trusted phone mismatch")
Path(sys.argv[1]).write_bytes(phone)
PY
cp -p "$cli" "$lib/$agent" "$units/$agent.service" "$units/$agent.socket" "$backup/"
if ! id "$core" >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --home-dir "$db" --shell /usr/sbin/nologin "$core"
fi
[[ $(id -u "$core") != 0 && $(id -gn "$core") == "$core" && $(getent passwd "$core" | cut -d: -f6-) == "$db:/usr/sbin/nologin" ]]
replace(){
    install -m 0755 "$1" "$2.plugin-new"
    mv -f "$2.plugin-new" "$2"
}
restore(){
    trap - ERR INT TERM
    echo "Migration failed at line $1. Restoring units and programs."
    systemctl stop "$agent.socket" "$agent.service" "$core.service" 2>/dev/null || true
    for f in "$lib/$agent.plugin" "$lib/$core" "$units/$core.service" "$units/$core.service.d" "$db" "$etc/trusted-phone"; do
        if [[ -e $f ]]; then mv "$f" "$backup/failed.${f##*/}"; fi
    done
    replace "$backup/janus" "$cli"
    replace "$backup/$agent" "$lib/$agent"
    cp -p "$backup/$agent.service" "$backup/$agent.socket" "$units/"
    systemctl daemon-reload
    systemctl start "$agent.socket" "$agent.service"
    echo "Old service started. Backup $backup"
    exit 1
}
trap 'restore $LINENO' ERR INT TERM
systemctl stop "$agent.socket" "$agent.service"
install -d -m 0700 -o "$core" -g "$core" "$db"
[[ -f $registry && ! -L $registry && ! -L ${registry%/*} ]]
install -m 0600 -o "$core" -g "$core" "$registry" "$db/devices.json"
install -m 0600 "$backup/phone" "$etc/trusted-phone"
for unit in "$agent.service" "$agent.socket" "$core.service"; do
    install -m 0644 "$stage/$unit" "$units/$unit"
done
if [[ -f $units/$agent.service.d/10-acceptance.conf ]]; then
    install -d -m 0755 "$units/$core.service.d"
    install -m 0644 "$units/$agent.service.d/10-acceptance.conf" "$units/$core.service.d/"
fi
replace "$stage/janus" "$cli"
replace "$stage/$core" "$lib/$core"
mv "$lib/$agent" "$backup/original-agent"
systemctl daemon-reload
flock -u 9
exec 9<&-
"$cli" plugin install remote-approval --file "$stage/$agent"
systemctl start "$agent.socket" "$core.service"
sleep 2
systemctl is-active --quiet "$core.service"
[[ -S /run/janus-approval/dispatch.sock && -S /run/janus-approval.sock ]]
"$cli" plugin info remote-approval | grep 'protocol 1  running'
after=$("$cli" approval transport show)
[[ $before == "$after" && $initial == "$(snapshot)" ]]
cmp -s "$registry" "$db/devices.json"
trap - ERR INT TERM
printf '%s\n' "$after" | grep -E '^(Transport|Configuration):'
echo "Migration OK - pairing, device ID and configuration unchanged"
