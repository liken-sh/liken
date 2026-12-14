#!/usr/bin/env bash
# Run from liken/. See upgrade.md for setup, evidence and cleanup.
set -Eeuo pipefail
: "${logs:?}" "${old:?}" "${new:?}"
[[ $logs = /* && -d $logs && $old != "$new" ]]
k=dev-cluster/kubectl
ns=liken-system
operator=liken-machine-operator
phase=${1:?baseline, target, mixed or restore}
trap 'echo "Failed at line $LINENO in $phase. Inspect $logs and restore the lab." >&2' ERR

api() {
    timeout 30 "$k" -n "$ns" "$@"
}

# Each watch lists first. After a disconnect (including node-1's
# reboot), ask for a fresh list under the original deadline.
observe() {
    local file=$1 predicate=$2 stream watcher match remaining
    shift 2
    echo "Waiting for $file"
    while (( (remaining = deadline - SECONDS) > 0 )); do
        exec {stream}< <(exec "$k" -n "$ns" get "$@" -w --output-watch-events -o json)
        watcher=$!
        match=false
        if timeout "$remaining" jq -nec --arg old "$old" --arg new "$new" \
            --arg uid "$uid" --arg last "$last" \
            "first(inputs | select(.type==\"ADDED\" or .type==\"MODIFIED\") |
                .object | select($predicate))" <&"$stream" >"$logs/$file.json"; then
            match=true
        fi
        exec {stream}<&-
        kill -KILL "$watcher" 2>/dev/null || true
        wait "$watcher" 2>/dev/null || true
        if $match; then return 0; fi
        sleep 2
    done
    echo "Deadline waiting for $file. See the last events in $logs/*.jsonl." >&2
    return 1
}
uid='' last=''

# containerd can report the manifest reference or the config digest.
image_ids() {
    local version=$1 manifest
    unsquashfs -cat "releases/dist/$version/liken.sqfs" \
        var/lib/rancher/k3s/agent/images/liken-machine-operator.tar >"$logs/image.tar"
    manifest=$(tar xOf "$logs/image.tar" index.json | jq -er '.manifests[0].digest')
    echo "$manifest"
    tar xOf "$logs/image.tar" "blobs/sha256/${manifest#sha256:}" | jq -er .config.digest
}

policy() {
    api patch machine "$1" --type=merge -p "{\"spec\":{\"rebootPolicy\":\"$2\"}}"
}

# Watch the image first. A broken binary may never write Machine status.
pod() {
    local node=$1 image=$2 template=$3 prefix=$4 uid=${5:-} name digest last
    digest=$(head -n 1 "$logs/$image.ids")
    last=$(tail -n 1 "$logs/$image.ids")
    observe "$prefix-pod" "
        .metadata.deletionTimestamp == null and .metadata.uid != \$uid and
        .metadata.annotations[\"liken.sh/os-version\"] == \"$template\" and
        any(.status.containerStatuses[]?; .name==\"operator\" and
            ((.imageID // \"\") | split(\"@\")[-1] | . == \"$digest\" or . == \$last)
            and (.ready or .state.waiting.reason==\"CrashLoopBackOff\"))" \
        pods -l "app=$operator" --field-selector "spec.nodeName=$node"
    name=$(jq -er .metadata.name "$logs/$prefix-pod.json")
    if jq -e 'any(.status.containerStatuses[]; .name=="operator" and (.ready|not))' \
        "$logs/$prefix-pod.json" >/dev/null; then
        api logs "$name" -c operator --previous | tee "$logs/$prefix.log" >&2
        return 1
    fi
    api logs "$name" -c operator >"$logs/$prefix.log"
    grep -Fx "$operator $image" "$logs/$prefix.log"
    if grep -F 'missing mount /drill-required' "$logs/$prefix.log"; then return 1; fi
}

heartbeat() {
    local node=$1 prefix=$2 last
    last=$(api get lease "$node" -o json | jq -er .spec.renewTime)
    # shellcheck disable=SC2016 # jq variables supplied by observe
    observe "$prefix-lease" '.spec.renewTime != null and .spec.renewTime != $last' leases \
        --field-selector "metadata.name=$node"
}

machine() {
    local node=$1 image=$2 slot=$3 prefix=$4 ready=true
    if [[ $prefix != trial-* ]]; then
        ready='.status.phase=="Ready" and (.status.pending | length)==0'
    fi
    observe "$prefix-machine" "
        .status.version.liken == \"$image\" and .status.boot.slot == \"$slot\" and
        .status.boot.time != null and ($ready) and
        all(.status.conditions[]; .type != \"RebootApproved\")" \
        machines --field-selector "metadata.name=$node"
}

check_lab() {
    api get cluster lab -o json | jq -er '
        select(.spec.releases.source=="http://10.0.2.2:8017/releases" and
               .spec.leaders==["node-1","node-2","node-3"]) | .metadata.uid'
}

baseline() {
    [[ ! -e $logs/policies ]]
    check_lab >"$logs/lab"
    api get cluster lab -o json | jq -e '.spec.version == null' >/dev/null
    for version in "$old" "$new"; do image_ids "$version" >"$logs/$version.ids"; done
    for node in node-{1..5}; do
        machine "$node" "$old" A "base-$node"
        pod "$node" "$old" "$old" "base-$node"
        grep -F "recorded the running release $old on slot A as proven" "$logs/base-$node.log"
    done
    api get machines -o json | jq -er '
        select([.items[].metadata.name] | sort == ["node-1","node-2","node-3","node-4","node-5"]) |
        .items[] | [.metadata.name,.spec.rebootPolicy] | @tsv' >"$logs/policies.tmp"
    mv "$logs/policies.tmp" "$logs/policies"
    for node in node-{1,2,3,5}; do policy "$node" Manual; done
    policy node-4 Auto
}

target() {
    api get disruptions -o json | jq -e '(.items|length)==0' >/dev/null
    api get machines -o json | jq -e '(.items|length)==5 and all(.items[];
        .spec.rebootPolicy == (if .metadata.name=="node-4" then "Auto" else "Manual" end)
        and all(.status.conditions[]; .type!="RebootApproved"))' >/dev/null
    api get cluster lab -o json | jq -e '.spec.version==null and (.status.rebootTurns|length)==0' >/dev/null
    for version in "$old" "$new"; do
        curl -fsS --max-time 20 "http://127.0.0.1:8017/releases/$version/release.yaml" >"$logs/$version.yaml"
        cmp "$logs/$version.yaml" "releases/dist/$version/release.yaml"
        digest=$(sha256sum "$logs/$version.yaml")
        jq -nc --arg v "$version" --arg d "sha256:${digest%% *}" '{version:$v,digest:$d}'
    done >"$logs/catalog"
    api patch cluster lab --type=merge -p "$(jq -sc --arg v "$new" \
        '{spec:{version:$v,releases:{catalog:.}}}' "$logs/catalog")"
}

exercise_change() {
    if [[ -n ${exercise:-} ]]; then timeout 180 "$exercise" "$@"; fi
}

mixed() {
    pod node-4 "$new" "$old" trial-node-4
    machine node-4 "$new" B trial-node-4
    heartbeat node-4 trial-node-4
    api logs "$(jq -r .metadata.name "$logs/trial-node-4-pod.json")" -c operator >"$logs/promotion.log"
    grep -F "promoted release $new on slot B to the proven record" "$logs/promotion.log"
    jq -es 'any(.[]; any(.object.status.rebootTurns[]?; .machine=="node-4"))' \
        "$logs/clusters.jsonl" >/dev/null
    observe returned 'all(.status.rebootTurns[]?; .machine!="node-4")' clusters --field-selector metadata.name=lab
    exercise_change node-4 new-image
    policy node-2 Auto
    # shellcheck disable=SC2016 # jq variables supplied by observe
    observe template '.spec.template.metadata.annotations["liken.sh/os-version"]==$new' \
        daemonsets --field-selector "metadata.name=$operator"
    pod node-4 "$new" "$new" refreshed-node-4 "$(jq -er .metadata.uid "$logs/trial-node-4-pod.json")"
    machine node-4 "$new" B refreshed-node-4
    exercise_change node-4 refreshed

    pod node-5 "$old" "$old" held-node-5
    api delete pod "$(jq -er .metadata.name "$logs/held-node-5-pod.json")" --wait=false
    pod node-5 "$old" "$new" held-again-node-5 "$(jq -er .metadata.uid "$logs/held-node-5-pod.json")"
    heartbeat node-5 held-again-node-5
    api get machine node-5 -o json >"$logs/held-again-node-5-machine.json"
    jq -es '.[0].status.boot.time==.[1].status.boot.time and .[1].status.version.liken==$old' \
        --arg old "$old" "$logs/"{base,held-again}-node-5-machine.json >/dev/null
    exercise_change node-5 new-template
    for node in node-{3,5,1}; do policy "$node" Auto; done
    verify
}

verify() {
    for node in node-{1..5}; do
        machine "$node" "$new" B "final-$node"
        pod "$node" "$new" "$new" "final-$node"
    done
    for node in node-{1..5}; do heartbeat "$node" "final-$node"; done
    api get machines -o json >"$logs/fleet.json"
    jq -e --arg new "$new" '(.items|length)==5 and all(.items[];
        .status.version.liken==$new and .status.boot.slot=="B" and
        .status.phase=="Ready" and .status.observedGeneration==.metadata.generation and
        (.status.pending|length)==0 and all(.status.conditions[]; .type!="RebootApproved"))' \
        "$logs/fleet.json" >/dev/null
    observe complete '(.status.rebootTurns|length)==0' clusters --field-selector metadata.name=lab
}

restore() {
    local node value held failed=0
    api patch cluster lab --type=merge -p '{"spec":{"version":null}}'
    # A machine can receive the policy edit before the Cluster edit.
    # Require the held operators to acknowledge withdrawal first.
    deadline=$((SECONDS + 180))
    api get machines -o json >"$logs/cleanup.json"
    held=$(jq -r '.items[] | select(.spec.rebootPolicy=="Manual") | .metadata.name' "$logs/cleanup.json")
    for node in $held; do
        observe "withdrawn-$node" '
            any(.status.conditions[]; .type=="VersionConverged" and .reason=="NoTarget")
            and all(.status.pending[]?; .condition!="VersionConverged")' \
            machines --field-selector "metadata.name=$node"
    done
    while read -r node value; do
        policy "$node" "$value" || failed=1
    done <"$logs/policies"
    return "$failed"
}

[[ $("$k" config view --minify -o jsonpath='{.clusters[0].cluster.server}') == https://127.0.0.1:16443 ]]
if [[ $phase != baseline ]]; then
    [[ -s $logs/policies && $(check_lab) == "$(<"$logs/lab")" ]]
fi
if [[ $phase != restore ]]; then
    if [[ ! -f $logs/recording ]]; then
        # Check again once inotify has subscribed, including a marker
        # that arrived while inotifywait was starting.
        exec {events}< <(exec timeout 180 inotifywait -m -e create "$logs" 2>&1)
        reader=$!
        until [[ -f $logs/recording ]]; do
            read -r -t 180 -u "$events" _ || break
        done
        kill "$reader" 2>/dev/null || true
        wait "$reader" 2>/dev/null || true
        [[ -f $logs/recording ]] || { echo "Check the recorder in $logs." >&2; exit 1; }
    fi
fi
deadline=$((SECONDS + 1200))
case $phase in
    baseline) baseline ;;
    target) target ;;
    mixed) deadline=$((SECONDS + 2400)); mixed ;;
    verify) verify ;;
    restore) restore ;;
    *) exit 2 ;;
esac
