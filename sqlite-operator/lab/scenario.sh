#!/usr/bin/env bash
# shellcheck disable=SC2154 # Set by run.sh.
# The runner sets the output directory and sources exactly one scenario.
source "$(dirname "${BASH_SOURCE[0]}")/guests.sh"
system=liken-system
ds=ds/sqlite-operator-node
export label=lab.sqlite.liken.sh/node=true
copies=2
active=$NODES
rate=${RATE:-2}
[[ $rate =~ ^[1-9][0-9]?$|^100$ ]]

pod() {
    kube -n "$1" get pods -l "$2" --field-selector="spec.nodeName=node-$3,status.phase=Running" -o json |
        jq -er '[.items[] | select(.metadata.deletionTimestamp==null)] | if length==1 then .[0].metadata.name else error("need one running pod") end'
}

instrument() {
    local p
    p=$(pod default app=instruments "$1") || return 1
    shift
    kube exec "$p" -- "$@"
}
control() {
    local p
    p=$(pod "$ns" app=writers "$1") || return 1
    kube -n "$ns" exec "$p" -- /workload control "$2"
}
# unmount_copy moves the writer and the keeper off a node, because the disk of a
# mounted copy is never safe to remove. writer_back returns the writer. With
# OnDelete, the change of the template restarts no other writer.
unmount_copy() {
    kube -n "$ns" patch ds writers --type=merge -p '{"spec":{"updateStrategy":{"type":"OnDelete","rollingUpdate":null},"template":{"spec":{"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"NotIn","values":["node-'"$1"'"]}]}]}}}}}}}'
    export cordoned=$1
    kube cordon "node-$1"
    # On a cordoned node, a pod that leaves waits some minutes for the edits that
    # no other node has.
    kube -n "$ns" delete pod -l 'app!=writers' --field-selector="spec.nodeName=node-$1" --wait=false
    CALL_TIMEOUT=420 kube -n "$ns" wait pod --all --field-selector="spec.nodeName=node-$1" --for=delete --timeout=400s
}
writer_back() {
    kube -n "$ns" patch ds writers --type=merge -p '{"spec":{"template":{"spec":{"affinity":null}}}}'
    retry 180 pod "$ns" app=writers "$1"
    retry 60 control "$1" pause
}
on_all() {
    local i
    for i in $(seq 1 "$active"); do control "$i" "$1"; done
}

await() {
    local node=${1:+node-$1} kind=${2:-commit} seconds=${3:-180}
    curl -fsS --max-time "$((seconds+5))" "$account/await?node=$node&kind=$kind&seconds=$seconds" > "$out/event.json"
    jq -e --arg kind "$kind" '.Kind==$kind or ($kind=="insert" and .Kind=="commit") or ($kind=="extra" and .Row.Extra==1)' "$out/event.json" >/dev/null
}

# no_ack requires that no edit of a node becomes durable for some seconds. Only
# a deadline from the live recorder counts as silence.
no_ack() {
    local status
    status=$(curl -sS --max-time "$(($2+10))" -o "$out/no-ack" -w '%{http_code}' \
        "$account/await?node=node-$1&kind=ack&seconds=$2")
    [[ $status == 408 ]] || { echo "node-$1 got a durable answer" >&2; return 1; }
}

# retry is for a state that neither kubectl wait nor the account reports.
retry() {
    local end=$((SECONDS+$1))
    shift
    until "$@"; do
        ((SECONDS<end)) || { echo "This did not succeed in time: $*" >&2; return 1; }
        sleep 1
    done
}

# The durations are the fault itself. End them on a host monotonic
# deadline even when a guest's clock is wrong. No readiness delay.
hold() {
    local fifo=$out/hold
    mkfifo "$fifo"
    exec 9<>"$fifo"
    rm "$fifo"
    read -r -t "$1" <&9 || [[ $? -gt 128 ]]
    exec 9>&-
}

# A drill measures its own recovery on the host's clock, and the summary shows
# the times. kubectl adds a part of a second to each.
start_watch() { watch=${EPOCHREALTIME/[.,]/}; }
took() {
    local us=$((${EPOCHREALTIME/[.,]/}-watch))
    printf '%s\t%d.%03d\n' "$1" "$((us/1000000))" "$((us/1000%1000))" >> "$out/times.tsv"
}

# metric adds the values of all series with this name on the agent of a node.
metric() {
    local p
    p=$(pod "$system" "$label" "$1") || return 1
    kube get --raw "/api/v1/namespaces/$system/pods/$p:9200/proxy/metrics" |
        awk -v name="$2" '{split($1,part,"{")} part[1]==name {sum+=$NF} END {printf "%d\n",sum}'
}

copy_event() {
    [[ -n $(kube -n "$ns" get events --field-selector "involvedObject.name=ledger-node-$1,reason=$2" -o name) ]]
}
copy_condition() {
    kube -n "$ns" wait "databasecopies.sqlite.liken.sh/ledger-node-$1" --for="condition=$2" --timeout="$3s"
}

start_account() {
    run=$(basename "$out")-$1
    account=http://127.0.0.1:19551/$run
    ledger=$out/$1.ndjson
    start_service account "$ledger" "$run"
}

database() {
    local i
    for i in $(seq 1 "$active"); do
        if ((i<=${durable:-$copies})); then
            kube label node "node-$i" lab.sqlite.liken.sh/durable=true --overwrite
        else
            kube label node "node-$i" lab.sqlite.liken.sh/durable=false --overwrite
        fi
    done
    sed "s/copies: 2/copies: $copies/" manifests/database.yaml | kube -n "$ns" apply -f -
    uid=$(kube -n "$ns" get databases.sqlite.liken.sh ledger -o jsonpath='{.metadata.uid}')
    [[ $uid =~ ^[a-f0-9-]{36}$ ]]
}

render_writers() {
    local lost=${LOST_SQL:-} # The workload has a default.
    # Use JSON strings to keep arbitrary SQL out of the YAML syntax.
    jq -n --arg run "$run" --arg rate "$rate" --arg conflicts "${CONFLICTS:-true}" --arg lost "$lost" \
        '{apiVersion:"apps/v1",kind:"DaemonSet",metadata:{name:"writers"},spec:{template:{spec:{containers:[{name:"writer",env:[
        {name:"ACCOUNT",value:("http://10.0.2.2:19551/"+$run)},
        {name:"RATE",value:$rate},{name:"CONFLICTS",value:$conflicts},
        {name:"LOST_SQL",value:$lost}]}]}}}}' > "$out/env.json"
    cp manifests/writers.yaml "$out/"
    cat > "$out/kustomization.yaml" <<'YAML'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources: [writers.yaml]
patches:
  - path: env.json
YAML
    timeout --foreground 30 kubectl --kubeconfig="$KUBECONFIG" kustomize "$out" > "$out/writers-rendered.yaml"
}

writers() {
    guard
    render_writers
    start_watch
    kube -n "$ns" apply -f "$out/writers-rendered.yaml"
    local i
    for i in $(seq 1 "$active"); do await "$i"; done
    await 1 ack
    took first_durable
}

versions() {
    kube get pods -A -o json | jq -r '.items[] | .status.containerStatuses[]? | [.image,.imageID]|@tsv' |
        sort -u > "$out/images.tsv"
    kube get nodes -o json | jq -r '.items[]|[.metadata.name,.status.nodeInfo.kubeletVersion,.status.nodeInfo.kernelVersion]|@tsv' > "$out/versions.tsv"
}

setup() {
    kube create namespace "$ns"
    export namespace_created=true
    start_account first
    database
    writers
    # containerd does not flush an image that it unpacks. After a power cut some
    # seconds later, the programs of the image are empty files, and the pod
    # fails with "exec format error" for good. The drills are about databases.
    local i
    for i in $(seq 1 "$active"); do instrument "$i" sync; done
    versions
}

finish() {
    local i
    on_all pause
    on_all end
    # No answer to a wait can come after the snapshots.
    on_all drain
    for i in $(seq 1 "$active"); do
        control "$i" "dump?nodes=$active" > "$out/node-$i.json"
        jq -e --arg node "node-$i" '.Node==$node' "$out/node-$i.json" >/dev/null
    done
    timeout --foreground 60 state/workload check "$ledger" "$out"/node-*.json
    for i in $(seq 1 "$active"); do
        jq -e --argjson n "$active" '.Rows as $rows | all(range(1;$n+1); $rows["end-\(.)"].Key!=null)' "$out/node-$i.json" >/dev/null
    done
}

rollout() { kube -n "$system" rollout status "$ds" --timeout=300s; }

drain() {
    local deployment
    deployment=$(kube -n "$ns" get deployments -o json | jq -er '.items|select(length==1)|.[0].metadata.name')
    kube -n "$ns" rollout status "deployment/$deployment" --timeout=300s
    [[ $(kube -n "$ns" get "deployment/$deployment" -o jsonpath='{.status.readyReplicas}') == "$copies" ]]
    kube -n "$ns" get pdb -o json | jq -e '.items|length==1' >/dev/null
    kube -n "$ns" get pods --field-selector=spec.nodeName=node-1 -o json |
        jq -e 'any(.items[]; .metadata.ownerReferences[0].kind=="ReplicaSet")' >/dev/null
    export cordoned=1
    start_watch
    CALL_TIMEOUT=400 kube drain node-1 --ignore-daemonsets --delete-emptydir-data --timeout=360s \
        --pod-selector="$(kube -n "$ns" get "deployment/$deployment" -o json | jq -er '.spec.selector.matchLabels|to_entries|map(.key+"="+.value)|join(",")|select(length>0)')"
    kube get node node-1 -o json | jq -e '.spec.unschedulable' >/dev/null
    kube -n "$ns" get pods --field-selector=spec.nodeName=node-1 -o json |
        jq -e 'all(.items[]; .metadata.labels.app=="writers")' >/dev/null
    took drain
    await 2
    kube uncordon node-1
    export cordoned=
    start_watch
    kube -n "$ns" rollout status "deployment/$deployment" --timeout=300s
    took keeper_back
    await 1 ack
}
