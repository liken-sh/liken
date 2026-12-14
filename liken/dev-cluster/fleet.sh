#!/usr/bin/env bash
# Install five fresh guests. See upgrade.md before starting.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${logs:?}" "${old:?}" "${new:?}" "${firmware:?}"
[[ $logs = /* && -d $logs && ! -e $logs/serve.pid && ! -e $logs/policies ]]
[[ $firmware = bios || $firmware = uefi ]]
[[ $old != "$new" && -f releases/dist/$new/release.yaml ]]
[[ $# == 0 || ($# == 1 && $1 == manual) ]]
if [[ -e dev-cluster/guests ]]; then
    echo "Check the lab and clear the disposable disks first. See dev-cluster/upgrade.md." >&2
    exit 1
fi

cleanup() {
    local status=$? item
    trap - EXIT INT TERM
    if [[ -s $logs/policies ]]; then
        timeout 360 dev-cluster/upgrade.sh restore || {
            echo "Could not restore all policies. Keep this fleet offline." >&2
            status=1
        }
    fi
    for item in record node-{5..1} serve; do
        dev-cluster/guests.sh stop "$item" || {
            echo "Could not stop $item. Check $logs/$item.pid." >&2
            status=1
        }
    done
    exit "$status"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

make kubeconfig dev-cluster/image/deployment.cpio
cp "releases/dist/$old/liken" "$logs/old-liken"
chmod +x "$logs/old-liken"
timeout 120 "$logs/old-liken" media "releases/dist/$old" \
    dev-cluster/image/deployment.cpio dev-cluster/image/old-install.cpio
dev-cluster/guests.sh start serve
for node in node-{1..5}; do
    timeout 600 make -C dev-cluster install NODE="$node" FIRMWARE="$firmware" \
        VMLINUZ="$PWD/releases/dist/$old/vmlinuz" INSTALL_CPIO=image/old-install.cpio \
        CONSOLE="file:$logs/install-$node.log"
    grep -aF "installing release $old," "$logs/install-$node.log"
    grep -aF 'installed to slot A' "$logs/install-$node.log"
    dev-cluster/guests.sh start "$node"
done

dev-cluster/guests.sh start record
timeout 1400 dev-cluster/upgrade.sh baseline
if [[ ${1:-} = manual ]]; then
    echo "Only node-4 is on Auto. Follow recovery.md here. Exit this shell to clean up."
    timeout --foreground 75m bash --noprofile --norc -i
else
    timeout 240 dev-cluster/upgrade.sh target
    timeout 2600 dev-cluster/upgrade.sh mixed
fi
