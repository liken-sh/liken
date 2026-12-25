#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" drain-busy; fi
bad=
# A drill that ended at the first answer would hide the other nodes.
evictable() {
    if copy_condition "$1" SafeToEvict=True 60; then
        took "evictable_$2"
    else
        echo "NOT EVICTABLE in 60 s: node $1, $2"
        bad=true
    fi
}
keepers() { kube -n "$ns" rollout status "$(kube -n "$ns" get deployments -o name)" --timeout=300s; }

setup
timeout -k 5 1700 kubectl --kubeconfig="$KUBECONFIG" --cache-dir="$PWD/state/cache" -n "$ns" \
    get databasecopies.sqlite.liken.sh -w -o json > "$out/copies.json" 2> "$out/copies.err" &
followed=$!
# The other four go on writing until the end.
control 5 pause
keepers
start_watch
for i in $(seq 1 "$active"); do evictable "$i" "$([[ $i == 5 ]] && echo idle || echo writing)"; done
# It must not be True only between two edits.
hold 30
for i in $(seq 1 "$active"); do start_watch; evictable "$i" later; done

selector=$(kube -n "$ns" get deployments -o json | jq -er '.items|select(length==1)|.[0].spec.selector.matchLabels|to_entries|map(.key+"="+.value)|join(",")|select(length>0)')
for i in $(seq 1 "$active"); do
    export cordoned=$i
    start_watch
    CALL_TIMEOUT=200 kube drain "node-$i" --ignore-daemonsets --delete-emptydir-data --timeout=180s --pod-selector="$selector"
    took drain
    start_watch
    evictable "$i" drained
    await "$((i%4+1))" ack 60
    kube uncordon "node-$i"
    export cordoned=
    start_watch
    keepers
    took keeper_back
done
unfollow
kube -n "$ns" get databasecopies.sqlite.liken.sh -o yaml > "$out/copies-end.yaml"
control 5 resume
await 5 ack
finish
[[ -z $bad ]]
