#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" flush-fails; fi
restarts() {
    kube -n "$system" get pod "$(pod "$system" "$label" "$1")" -o json |
        jq -er '.status.containerStatuses[]|select(.name=="agent")|.restartCount'
}
# The first error of a flush ends the journal of ext4, and the file system
# takes no more writes.
read_only() { instrument 2 sh -c 'touch /disk/lab-probe 2>&1 | grep -q "Read-only file system"'; }
# A program gets the error of SQLite, and not a commit that the disk lost.
write_refused() {
    ! control 2 conflict 2> "$out/refused.txt" &&
        grep -E 'disk I/O error|readonly database|unable to open database' "$out/refused.txt"
}

others=$(seq 1 "$NODES" | grep -vx 2 | paste -sd,)
# Two other durable nodes have to hold the rows before the disk of node 2 can go.
durable=3
setup
# Only node 2 has the marker, and its disk still kept it.
partition peers 2 "$others"
await 2
control 2 pause
control 2 'marker?wait=no'
control 2 checkpoint
follow_copy 2
before=$(restarts 2)
fail_disk 2 flush
start_watch
retry 60 write_refused
took write_refused_seen
retry 60 read_only
# With no pod on the copy, only the edits that wait and the disk keep it unsafe.
version=$(copy_version 2)
unmount_copy 2
retry 60 unsafe_unmounted 2
unsafe_since "$version"
heal

# With node 3 away, an edit of another node is durable only when node 2 has it
# on its disk. Node 2 can keep nothing, so it must not say so.
partition peers 3 1,2,4,5
hold 10 # Answers from before the cut can still arrive.
echo "Links of the agent on node 1: $(metric 1 sqlite_peer_link_up)"
no_ack 1 30
no_ack 4 30
copy_condition 2 DiskFailed=True 180
heal
# One start again is no fault, and a loop is.
hold 60
after=$(restarts 2)
((after-before<=1)) || { echo "The agent of node 2 started $((after-before)) times" >&2; exit 1; }

# A new boot with a disk that is well. No other step repairs anything.
power_cut 2
failing=
start_watch
guest 2 run
off=
ready 2
# This step is about the edit that waited. While other nodes write, SafeToRemove
# can stay False for a reason of its own, and that would hide the result here.
# The drill remove-disk requires it with all writers at work.
for i in $(tr , ' ' <<< "$others"); do control "$i" pause; done
copy_condition 2 SafeToRemove=True 300
took boot_to_safe
unfollow
writer_back 2
on_all resume
await 2 ack
finish
jq -se 'all(.[]; .Rows.marker.Value=="sqlite-lab-bit-marker-314159")' "$out"/node-*.json
