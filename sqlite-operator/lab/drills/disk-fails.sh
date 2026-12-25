#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034,SC2016
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" disk-fails; fi
others=$(seq 1 "$NODES" | grep -vx 2 | paste -sd,)
# Two other durable nodes have to hold the rows before the disk of node 2 can go.
durable=3
setup
# From here, only node 2 has the marker.
partition peers 2 "$others"
await 2
control 2 'marker?wait=no'
on_all pause
control 2 checkpoint
unmount_copy 2
damage_index 2
follow_copy 2
slow_agent 2
# Stop the agent when the damaged file is aside, and nobody has read it yet.
with_agent 2 '
    echo armed # Below, grep has -a, because a power cut leaves zeros in a log.
    find_agent
    until ls -d "/disk/sqlite/kept/"*".$1.unread" 2>/dev/null; do sleep 0.02; done
    kill -STOP "$found"
    if grep -ahF "$1" /proc/1/root/var/log/pods/liken-system_sqlite-operator-node-*/agent/*.log | grep -aq "Read a damaged file"; then echo late; exit 1; fi
' "$uid" > "$out/aside.txt" &
aside=$!
retry 30 grep -qx armed "$out/aside.txt"
restore_agent
wait "$aside" || { cat "$out/aside.txt" >&2; exit 1; }
unslow_agent
kept=$(sed -n 's|^/disk/|/|p' "$out/aside.txt")
[[ $kept =~ ^/sqlite/kept/[0-9]+\.$uid\.unread$ ]]

# The sector with the only copy of the marker cannot be read. The memory still
# has the file, so the guest has to forget it.
freeze 2
sector=$(timeout --foreground 120 bash sector.sh state/node-2/data.raw "$out" "$kept/database.sqlite")
fail_disk 2 read "$sector"
thaw
version=$(copy_version 2)
start_watch
with_agent 2 'echo 3 > /proc/sys/vm/drop_caches; kill -CONT "$(agent)"'
copy_condition 2 DiskFailed=True 180
took disk_failed_seen
heal
# The other nodes now have all the rest. The agent gets time to say so. Its
# file stays, with one of the names of a file that is not back as a whole.
sleep 60
instrument 2 sh -c 'ls -d "/disk/sqlite/kept/"*".$1.unread" "/disk/sqlite/kept/"*".$1.incomplete" 2>/dev/null | grep .' sh "$uid"
unsafe_since "$version"
kube -n "$ns" wait "databasecopies.sqlite.liken.sh/ledger-node-2" --timeout=60s \
    --for='jsonpath={.status.conditions[?(@.type=="SafeToRemove")].reason}=DamagedFileNotRead'

# The sector is well again, and the disk refuses to keep what it gets. The agent
# reads a file that failed again after a new boot, and not after a start of its
# own. A flush that fails during the boot would hit the file system first, so
# the node boots without its agent.
clock_reset
remove_agent 2
well_disk 2
power_cut 2
guest 2 run
off=
ready 2
CALL_TIMEOUT=10 retry 180 with_agent 2 'agent /workload'
instrument 2 dmesg -C
fail_disk 2 flush
restore_agent
retry 180 instrument 2 sh -c 'dmesg | grep -i "error, dev vdd"'
sleep 30
unsafe_since "$version"

# A new boot with a disk that is well.
power_cut 2
failing=
guest 2 run
off=
ready 2
start_watch
copy_condition 2 SafeToRemove=True 300
took boot_to_safe
unfollow
writer_back 2
on_all resume
await 2 ack
caught_up 1
finish
jq -se 'all(.[]; .Rows.marker.Value=="sqlite-lab-bit-marker-314159")' "$out"/node-*.json
