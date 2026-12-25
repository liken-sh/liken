#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" import; fi
rows=${ROWS:-200000}
[[ $rows =~ ^[1-9][0-9]{2,5}$ ]] || { echo 'ROWS must be 100 to 999999' >&2; exit 2; }
program() {
    local p
    p=$(pod "$ns" app=writers "$1") || return 1
    shift
    kube -n "$ns" exec "$p" -- /workload "$@"
}
# job runs one command of the workload as a pod of its own. Its numbers are in
# the log of the pod, so they stay when a connection to the API server breaks.
job() {
    local name=$1 node=$2
    shift 2
    # shellcheck disable=SC2016 # The names belong to jq.
    kube -n "$ns" get ds writers -o json | jq --arg name "$name" --arg node "node-$node" \
        '{apiVersion:"v1",kind:"Pod",metadata:{name:$name,labels:{app:"measure"}},
          spec:(.spec.template.spec | .nodeName=$node | .restartPolicy="Never" | .containers[0].args=$ARGS.positional)}' \
        --args "$@" | kube -n "$ns" apply -f -
}
tell() { CALL_TIMEOUT=30 kube -n "$ns" exec "$1" -- /workload tell "$2"; }
ended() {
    phase=$(CALL_TIMEOUT=30 kube -n "$ns" get pod "$1" -o jsonpath='{.status.phase}') || return 1
    [[ $phase == Succeeded || $phase == Failed ]]
}
# said waits for the first line of a job. An import writes one at its end, and the
# phase of the pod comes some seconds later.
said() {
    CALL_TIMEOUT=900 kube -n "$ns" logs -f "$1" > "$out/said" || true
    [[ -s $out/said ]]
}
numbers() { CALL_TIMEOUT=60 kube -n "$ns" logs "$1"; }
# save_edits keeps what the program that measures has said until now.
save_edits() { numbers measure > "$out/edits.part" && mv "$out/edits.part" "$out/edits.tsv"; }
result() {
    retry 900 ended "$1"
    [[ $phase == Succeeded ]] || { numbers "$1" >&2; return 1; }
    retry 60 numbers "$1" > "$out/$1.tsv"
}

# busy gives how much of one CPU the k3s of a node uses, in percent, over 20
# seconds. Its server once collected garbage without a pause, and an import on
# that node then measured mostly k3s.
busy() {
    # shellcheck disable=SC2016 # Expanded inside the guest.
    instrument "$1" sh -ec '
        used() {
            for p in /proc/[0-9]*; do
                case $(cat "$p/comm" 2>/dev/null) in k3s-server|k3s-agent) cut -d" " -f14,15 "$p/stat"; return ;; esac
            done
            exit 1
        }
        set -- $(used); before=$(($1+$2)); sleep 20
        set -- $(used); echo $((($1+$2-before)/20))'
}
all_idle() {
    local i percent
    for i in $(each_node); do
        percent=$(busy "$i") || return 1
        echo "k3s of node-$i uses $percent % of one CPU"
        ((percent<60)) || return 1
    done
}
# server_state shows the memory of the k3s server, and what Go does to stay
# below its limit. The lists of our copies must not grow while nothing happens.
server_state() {
    kube get --raw /metrics > "$out/metrics.1"
    hold 20
    kube get --raw /metrics > "$out/metrics.2"
    awk -v when="$1" '
        /^go_gc_gomemlimit_bytes / {limit=$2} /^go_gc_heap_live_bytes / {live=$2}
        /^go_memory_classes_total_bytes / {all=$2} /^go_memory_classes_heap_released_bytes / {released=$2}
        /^go_gc_cycles_total_gc_cycles_total / {if (FNR==NR) first=$2; else gc=$2-first}
        /^apiserver_request_total/ && /resource="databasecopies"/ && /verb="LIST"/ {if (FNR==NR) lists+=$NF; else later+=$NF}
        END {printf "k3s server %s: live heap %d MB, %d of %d MB in use, %.1f collections a second, lists of databasecopies %d and %d\n",
            when, live/1e6, (all-released)/1e6, limit/1e6, gc/20, lists, later}' "$out/metrics.1" "$out/metrics.2"
}

# during measures alone for 30 seconds, then until every row of the import is
# durable, and then until every node has the rows. The database grows with each
# import, so the line says how many rows the ones before it added.
imports=0
during() {
    local name=$1 node=$2 i this=import-$((imports+1))
    job "$this" "$node" import-when-told "$rows" "${@:3}"
    kube -n "$ns" wait "pod/$this" --for=condition=Ready --timeout=120s
    retry 60 tell measure "$name, before"
    hold 30
    retry 60 tell measure "$name, import"
    retry 60 tell "$this" go
    retry 900 said "$this"
    retry 60 tell measure "$name, after"
    result "$this"
    sed "s/^/$name\t/; s/\$/\t$((imports*rows))/" "$out/$this.tsv" | tee -a "$out/import.tsv"
    for i in $(each_node); do CALL_TIMEOUT=130 retry 600 program "$i" caught-up; done
    retry 60 save_edits
    imports=$((imports+1))
}

retry 300 all_idle
server_state before
kube create namespace "$ns"
namespace_created=true
database
# The other writers of the lab would hide what the import costs.
sed 's/args: \[write\]/args: [idle]/' manifests/writers.yaml | kube -n "$ns" apply -f -
kube -n "$ns" rollout status ds/writers --timeout=300s
versions
for i in $(each_node); do CALL_TIMEOUT=130 retry 300 program "$i" caught-up; done

# The same rows in an ordinary SQLite file on the disk of the copies, before
# anything else writes there.
plain=$(pod default app=instruments 1)
kube exec -i "$plain" -- sh -c 'cat > /tmp/workload; chmod +x /tmp/workload; mkdir -p /disk/lab-plain' < state/workload
for each in "$rows" 500; do
    CALL_TIMEOUT=700 kube exec "$plain" -- /tmp/workload import-plain /disk/lab-plain "$rows" "$each" | sed "s/^/plain SQLite\t/; s/\$/\t0/" | tee -a "$out/import.tsv"
done
kube exec "$plain" -- rm -r /disk/lab-plain /tmp/workload

job measure 1 trickle 200
kube -n "$ns" wait pod/measure --for=condition=Ready --timeout=120s
# Nodes 1 and 2 are the durable ones. An edit of node 1 is durable when node 2
# has it, and node 2 cannot take it while an import there holds the lock.
during 'node 1, one transaction' 1 "$rows"
during 'node 1, 500 in each' 1 500
during 'node 1, durable every 5000' 1 500 5000
during 'node 2, one transaction' 2 "$rows"
during 'node 2, 500 in each' 2 500
during 'node 2, durable every 5000' 2 500 5000
during 'node 3, one transaction' 3 "$rows"
during 'node 3, 500 in each' 3 500
during 'node 3, durable every 5000' 3 500 5000
# The program ends with this, so the answer can be missing.
tell measure '' || true
result measure
mv "$out/measure.tsv" "$out/edits.tsv"
state/workload report-trickle < "$out/edits.tsv" > "$out/latency.tsv"
# The agent can need the lock of SQLite too, before a row leaves the node. This
# has no limit to pass, because no program can commit in that time either.
job behind-lock 1 behind-lock 10 5
result behind-lock
server_state after

echo 'Import: rows, transactions, seconds to the last commit, seconds from there to durable, rows of the imports before, times the seconds of plain SQLite to the last commit'
awk -F'\t' -v OFS='\t' '$1=="plain SQLite" {plain[$3]=$4; print; next} {print $0, (plain[$3]>0 ? sprintf("%.1f", $4/plain[$3]) : "-")}' "$out/import.tsv"
echo 'One edit each 200 ms on node 1, in milliseconds: samples, median, 99 %, maximum'
cat "$out/latency.tsv" "$out/behind-lock.tsv"
# Only an import that waits for its own rows leaves room for the edits of other
# programs, so the limit is for that one. The others show what it costs not to
# wait, and the wait for the lock is shown too.
awk -F'\t' '$1 ~ /durable every 5000/ && $2=="lock to durable" {seen++; if ($3==0 || $5>=1000) {print "Not below one second: " $0; bad=1}}
    END {exit bad || seen!=9}' "$out/latency.tsv"
