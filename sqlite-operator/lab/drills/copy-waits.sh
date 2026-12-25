#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" copy-waits; fi
eviction_safe() {
    kube -n "$ns" wait database.sqlite.liken.sh/ledger --timeout=180s \
        --for="jsonpath={.status.conditions[?(@.type==\"EvictionSafe\")].reason}=$2"
    kube -n "$ns" wait database.sqlite.liken.sh/ledger --timeout=10s --for="condition=EvictionSafe=$1"
}
# spare_beside_waiting requires that the message names the copy that waits. The
# reason is the same as in a cluster where nothing waits.
spare_beside_waiting() {
    eviction_safe True SpareKeeperReady
    CALL_TIMEOUT=10 retry 60 names_waiting
}
names_waiting() {
    kube -n "$ns" get database.sqlite.liken.sh/ledger -o json |
        jq -e '.status.conditions[]|select(.type=="EvictionSafe")|.status=="True" and (.message|endswith(": node-2"))' >/dev/null
}
# drain_keeper evicts only the keeper, through the budget. The drain cordons the
# node, also when it is refused.
drain_keeper() {
    cordoned="$cordoned $1"
    CALL_TIMEOUT=$(($2+30)) kube drain "node-$1" --ignore-daemonsets --delete-emptydir-data --timeout="$2s" \
        --pod-selector="$keeper_selector"
}
uncordon() {
    kube uncordon "node-$1"
    cordoned=${cordoned/ $1/}
}
budget() {
    kube -n "$ns" get pdb -o json | jq -e --argjson allowed "$1" \
        '.items|length==1 and .[0].status.disruptionsAllowed==$allowed' >/dev/null
}

# Every durable node has a keeper.
copies=3
setup
keeper_selector=$(kube -n "$ns" get deployments -o json | jq -er '.items|select(length==1)|.[0].spec.selector.matchLabels|to_entries|map(.key+"="+.value)|join(",")')
keepers=$(kube -n "$ns" get deployments -o name)
kube -n "$ns" rollout status "$keepers" --timeout=300s
eviction_safe True SpareKeeperReady

# Only node 2 has the marker.
partition peers 2 "$(seq 1 "$NODES" | grep -vx 2 | paste -sd,)"
await 2
on_all pause
control 2 'marker?wait=no'
# The agent writes to the file too, so it goes before the checkpoint.
remove_agent 2
control 2 checkpoint
freeze 2
power_cut 2
frozen=
timeout --foreground 120 bash flip.sh state/node-2/data.raw "$out" "$uid" page
guest 2 run
off=
ready 2
CALL_TIMEOUT=10 retry 180 with_agent 2 'agent /workload'
# Another program took all the space, and that of the reserve too.
fill 2
instrument 2 rm -f /disk/sqlite/reserve
fill_reserve
start_watch
restore_agent
kube -n "$ns" wait databasecopies.sqlite.liken.sh/ledger-node-2 --timeout=300s \
    --for='jsonpath={.status.conditions[?(@.type=="SafeToRemove")].reason}=DamagedFileNotKept'
kube -n "$ns" wait databasecopies.sqlite.liken.sh/ledger-node-2 --timeout=30s --for=condition=SafeToEvict=False
took damage_to_waiting
heal

# The other nodes get their updates, one after the other.
spare_beside_waiting
drain_keeper 3 360
eviction_safe False CopyClosed
# The keeper of node 1 has the last open copy.
if drain_keeper 1 30 > "$out/refused.txt" 2>&1; then echo 'The last open copy could be evicted' >&2; exit 1; fi
grep -m1 "disruption budget" "$out/refused.txt"
uncordon 1
uncordon 3
spare_beside_waiting
retry 180 budget 1
drain_keeper 1 360
uncordon 1
spare_beside_waiting

# Space is all that a person has to give.
start_watch
unfill
CALL_TIMEOUT=700 copy_condition 2 Damaged=False 660
took space_to_repaired
kube -n "$ns" rollout status "$keepers" --timeout=300s
eviction_safe True SpareKeeperReady
retry 180 budget 1
# The writer of node 2 waited for its mount.
retry 300 control 2 pause
on_all resume
await 2 ack
took space_to_durable
finish
jq -se 'all(.[]; .Rows.marker.Value=="sqlite-lab-bit-marker-314159")' "$out"/node-*.json
