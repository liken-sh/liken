#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" remove-disk; fi
# Two other durable nodes have to hold the rows before the disk of node 2 can go.
durable=3
setup
follow_copy 2
# No writer pauses in this drill, because a person replaces a disk while the
# database is in use. unmount_copy cordons the node.
start_watch
unmount_copy 2
took cordon_to_no_pod
start_watch
copy_condition 2 SafeToRemove=True 30
took no_pod_to_safe
# From here on, node 2 must not count for a durable answer. With node 3 away,
# only node 2 could confirm an edit of node 1.
partition peers 3 1,2,4,5
hold 10 # Answers from before the cut can still arrive.
no_ack 1 20
heal
copy_condition 2 SafeToRemove=True 60
power_cut 2
timeout --foreground 120 bash wipe.sh state/node-2/data.raw "$out"
unfollow
start_watch
guest 2 run
off=
ready 2
# shellcheck disable=SC2016 # Expanded inside the guest.
CALL_TIMEOUT=10 retry 180 instrument 2 sh -c 'test ! -e "/disk/sqlite/copies/$1/database.sqlite"' sh "$uid"
# A DaemonSet starts its pod on a cordoned node too, so the new copy can fill
# before the node counts again.
writer_back 2
caught_up 2 boot_to_new_copy
kube uncordon node-2
cordoned=
control 2 resume
await 2 ack
# Now node 2 counts again, and with node 3 away it is the only one that can
# confirm an edit of node 1.
partition peers 3 1,2,4,5
hold 10
await 1 ack 60
heal
finish
