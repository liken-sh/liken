#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" full; fi
others=$(seq 1 "$NODES" | grep -vx 2 | paste -sd,)
# Two other durable nodes have to hold the rows before the disk of node 2 can go.
durable=3
setup
fill 2
start_watch
copy_condition 2 DiskFull=True 60
took disk_full_seen
# The reserve is there for this: the program still commits. Only node 2 has the
# marker.
partition peers 2 "$others"
control 2 'marker?wait=no'
fill_reserve
# The log of the database has room for some commits before it has to grow.
await 2 full 600
await 1
# With no pod on the copy, only the edits that wait and the disk keep it unsafe.
unmount_copy 2
retry 60 unsafe_unmounted 2
power_cut 2
guest 2 run
off=
ready 2
CALL_TIMEOUT=10 retry 180 instrument 2 test -s /disk/lab-reserve
CALL_TIMEOUT=10 retry 180 with_agent 2 agent
# The agent gets time to work with the full disk.
sleep 60
heal
unfill
start_watch
copy_condition 2 DiskFull=False 60
writer_back 2
control 2 resume
await 2 ack
took space_to_durable
finish
jq -se 'all(.[]; .Rows.marker.Value=="sqlite-lab-bit-marker-314159")' "$out"/node-*.json
