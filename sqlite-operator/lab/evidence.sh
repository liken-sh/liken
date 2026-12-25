#!/usr/bin/env bash
# shellcheck disable=SC2154 # Set by run.sh.
# Always keep an out-of-band disk image. The API, agent and even the
# guest itself can be the failure. The pods disk includes /var/log/pods.
capture() (
    set +e
    local dir=$out/failure i disk
    mkdir -p "$dir"
    export CALL_TIMEOUT=15
    for kind in nodes pods events databases.sqlite.liken.sh databasecopies.sqlite.liken.sh pdb; do
        kube get "$kind" -A -o yaml >"$dir/$kind.yaml" 2>>"$dir/status.err"
    done
    kube -n "$system" logs deployment/sqlite-operator >"$dir/operator.log" 2>&1
    # The numbers of a measurement that did not come to its end.
    for p in $(kube -n "$ns" get pods -l app=measure -o name); do
        kube -n "$ns" logs "$p" > "$dir/${p#pod/}.tsv" 2>&1
    done
    for i in $(each_node); do
        cat state/node-"$i"/*.log >"$dir/node-$i.log"
        for disk in data pods; do
            timeout --foreground 90 cp --reflink=auto --sparse=always "state/node-$i/$disk.raw" "$dir/node-$i-$disk.raw"
        done
        p=$(pod "$system" "$label" "$i") || p=
        if [[ -n $p ]]; then
            kube -n "$system" logs "$p" -c agent > "$dir/agent-$i.log" 2>&1
            kube -n "$system" logs "$p" -c agent --previous > "$dir/previous-$i.log" 2>&1
            kube get --raw "/api/v1/namespaces/$system/pods/$p:9200/proxy/metrics" > "$dir/metrics-$i.txt" 2>&1
        fi
        instrument "$i" tar -C /disk -cf - sqlite/copies >"$dir/copies-$i.tar" 2>"$dir/copies-$i.err"
    done
    echo "Evidence in $dir" >&2
)
