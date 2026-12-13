#!/usr/bin/env bash
# smoke.sh owns the guest and stops this process group if the guest exits.
set -euo pipefail

drill=$1
firmware=$2
hardware=$3
ready_timeout=$4
SECONDS=$5

kubectl=("../k3s/dist/$(<../k3s/VERSION)/k3s" kubectl --kubeconfig identity/kubeconfig)

# A collection watch starts with the current objects and follows changes
# from the list's resource version, even when node-1 doesn't exist yet.
# Keep the reader in this shell so a failed check can show the last report.
watch_until() {
    local deadline=$1 check=$2 fields=$3
    shift 3
    local stream watcher event report matched remaining first
    while (( SECONDS < deadline )); do
        exec {stream}< <(exec "${kubectl[@]}" get "$@" --watch --output-watch-events \
            -o jsonpath='{.type}{" "}'"$fields"'{"\n"}' 2>/dev/null)
        watcher=$!
        matched=false
        first=true
        while (( (remaining = deadline - SECONDS) > 0 )) &&
              read -r -t "$remaining" -u "$stream" event report; do
            (( (remaining = deadline - SECONDS) > 0 )) || break
            case "$event" in
                ERROR) break ;;
                ADDED | MODIFIED | DELETED)
                    if "$check" "$event" "$report" "$first" "$remaining"; then
                        matched=true
                        break
                    elif (( $? == 2 )); then
                        # A failed list request needs a fresh watch even if
                        # the objects never change again.
                        break
                    fi
                    first=false ;;
            esac
        done
        exec {stream}<&-
        # This read-only client has nothing to flush. A client stuck
        # handling TERM could otherwise hold the drill past its deadline.
        kill -KILL "$watcher" 2>/dev/null || true
        wait "$watcher" 2>/dev/null || true
        if "$matched"; then
            return 0
        fi

        # The API may still be starting or may have closed the watch.
        (( SECONDS < deadline )) || return 1
        sleep 1
    done
    return 1
}

node_ready() {
    [[ $1 != DELETED && ( $2 == 'True|' || $2 == 'True|false' ) ]]
}

node_fields='{.object.status.conditions[?(@.type=="Ready")].status}{"|"}{.object.spec.unschedulable}'
if ! watch_until "$ready_timeout" node_ready "$node_fields" nodes --field-selector=metadata.name=node-1; then
    echo "$drill: node-1 was not Ready within ${ready_timeout}s" >&2
    exit 1
fi
echo "$drill: node-1 is Ready after ${SECONDS}s, booted from disk under $firmware"

# Check the default table and the override that only the virtio machine
# declares. Both must be present on the same report as the command line.
sysctls="" cmdline=""
machine_reports() {
    [[ $1 != DELETED ]] || return 1
    IFS='|' read -r sysctls cmdline <<< "$2"
    [[ $sysctls == *'"kernel.pid_max":"4194304"'* &&
       $cmdline == *"rdinit=/liken"* &&
       ( $hardware != virtio || $sysctls == *'"vm.max_map_count":"524288"'* ) ]]
}

machine=(machines --field-selector=metadata.name=node-1)
report_fields='{.object.status.sysctls}{"|"}{.object.status.boot.commandLine}'
if ! watch_until "$((SECONDS + 90))" machine_reports "$report_fields" "${machine[@]}"; then
    echo "$drill: the machine did not report what it should" >&2
    echo "$drill: status.sysctls: $sysctls" >&2
    echo "$drill: status.boot.commandLine: $cmdline" >&2
    exit 1
fi
echo "$drill: status carries liken's kernel settings and the boot command line"

# On a fresh cluster, k3s writes a checksum only after applying a
# manifest. A watch gives us one AddOn at a time. Check the whole list
# and skip initial events already covered by that list.
addons=(addons.k3s.cattle.io -n kube-system)
snapshot="" pending=""
manifests_applied() {
    local first=$3 remaining=$4
    if [[ $first == false && $1 == ADDED && $'\n'$snapshot$'\n' == *$'\n'"$2"$'\n'* ]]; then
        return 1
    fi
    (( remaining <= 5 )) || remaining=5
    snapshot=$(timeout --foreground -s KILL "$remaining" \
        "${kubectl[@]}" get "${addons[@]}" \
        -o jsonpath='{range .items[*]}{.metadata.name}={.spec.checksum}{"\n"}{end}') || return 2
    pending="$(awk -F= '$2 == "" { printf "%s ", $1 }' <<< "$snapshot")"
    [[ -n $snapshot && -z $pending ]]
}

addon_fields='{.object.metadata.name}={.object.spec.checksum}'
if ! watch_until "$((SECONDS + 120))" manifests_applied "$addon_fields" "${addons[@]}"; then
    if [[ -z $snapshot ]]; then
        echo "$drill: the drill could not read k3s's Addons" >&2
    else
        echo "$drill: k3s did not apply these manifests: $pending" >&2
        echo "$drill: k3s's last error from its deploy controller:" >&2
        grep "Failed to process config" guests/node-1/console.log | tail -n 1 >&2 || true
    fi
    exit 1
fi
echo "$drill: k3s applied every manifest in its auto-deploy directory"

[[ $hardware == emmc ]] || exit 0

walked="" backing=""
disk_report() {
    [[ $1 != DELETED ]] || return 1
    IFS='|' read -r walked backing <<< "$2"
    [[ -n $walked ]]
}

emmc_failed() {
    echo "$drill: $1" >&2
    echo "$drill: status.hardware.blockDevices: $walked" >&2
    echo "$drill: status.storage role devices: $backing" >&2
    exit 1
}

# Each named role must have a device. A role backed by memory would
# otherwise disappear from the report.
disk_fields='{.object.status.hardware.blockDevices[*].name}{"|"}'
for role in biosBoot bootHome systemA systemB machineState \
    machineEphemeral clusterState podStorage podEphemeral; do
    disk_fields+="{.object.status.storage.${role}.device} "
done
watch_until "$((SECONDS + 90))" disk_report "$disk_fields" "${machine[@]}" ||
    emmc_failed "the disk walk did not report the card"

# QEMU also reports an empty DVD drive. Look for the card by prefix
# because its index can change between boots.
card=""
for device in $walked; do
    case "$device" in
    *boot[0-9] | *rpmb | *gp[0-9])
        emmc_failed "the disk walk reported the hardware area $device" ;;
    mmcblk[0-9]*)
        [[ -z "$card" ]] || emmc_failed \
            "the disk walk reported two mmc disks, $card and $device"
        card="$device" ;;
    esac
done
[[ -n "$card" ]] || emmc_failed \
    "the disk walk did not report the card"

read -r -a partitions <<< "$backing"
(( ${#partitions[@]} == 9 )) || emmc_failed \
    "all nine storage roles should sit on the card, and ${#partitions[@]} name a partition"

for partition in "${partitions[@]}"; do
    [[ "$partition" == "$card"p* ]] || emmc_failed \
        "role partition $partition is not a partition of $card"
done

echo "$drill: the disk walk kept the card and skipped its hardware areas"
