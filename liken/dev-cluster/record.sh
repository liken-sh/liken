#!/usr/bin/env bash
# guests.sh bounds the recording and signals the whole group on shutdown.
set -euo pipefail
: "${logs:?set logs to the absolute directory for this run}"
[[ $logs = /* && -d $logs ]] || exit 2
umask 077
ready=$(mktemp -d "$logs/streams.XXXXXX")
trap 'rm -f "$logs/recording" "$ready"/*.ready; rmdir "$ready"' EXIT
trap 'exit 0' TERM INT

record() {
    local kind=$1 fields=$2
    shift 2
    while true; do
        # kubectl watches from the list's resourceVersion. After a disconnect
        # the next list reports the current objects as ADDED events again.
        dev-cluster/kubectl get "$kind" "$@" --watch --output-watch-events -o json |
            jq --unbuffered -c '
                select(.type == "ADDED" or .type == "MODIFIED" or .type == "DELETED")
                | {at: (now | todateiso8601), type, object: (.object |
                  {metadata: (.metadata | {name, uid, resourceVersion, generation})}
                  + ('"$fields"'))}' |
            {
                if IFS= read -r first; then
                    printf '%s\n' "$first"
                    touch "$ready/$kind.ready"
                    streams=("$ready"/*.ready)
                    if (( ${#streams[@]} == 5 )); then touch "$logs/recording"; fi
                    cat
                fi
            } >>"$logs/$kind.jsonl" || echo "$kind watch failed" >&2
        rm -f "$ready/$kind.ready" "$logs/recording"
        echo "$(date -u +%FT%TZ) $kind watch ended, reconnecting" >&2
        sleep 1
    done
}

system=(-n liken-system -l 'app.kubernetes.io/name in (liken-machine-operator,liken-cluster-operator,liken-iscsid,machine-logs)')
record machines '{
    spec: {rebootPolicy: .spec.rebootPolicy},
    status: (.status | {phase, observedGeneration, version: {liken: .version.liken},
        boot: (.boot | {time, slot, manifestSource, manifestHash, clusterManifestSource,
            clusterManifestHash, systemRejection}),
        firmware: {bootOrder: .firmware.bootOrder},
        pending: [.pending[]? | {condition, kind, hash}],
        conditions: [.conditions[]? | {type, status, reason, lastTransitionTime,
            message: (if .type=="VersionConverged" then .message else null end)}]})}' &
record clusters '{spec: {version: .spec.version}, status: (.status | {phase, rebootTurns})}' &
record pods '{
    metadata: (.metadata | {name, uid, resourceVersion,
        annotations: {"liken.sh/os-version": .annotations["liken.sh/os-version"]}}),
    spec: {nodeName: .spec.nodeName},
    status: {phase: .status.phase, containerStatuses: [.status.containerStatuses[]? |
        {name, imageID, ready, restartCount}]}}' "${system[@]}" &
record daemonsets '{
    spec: {template: {metadata: {annotations: {"liken.sh/os-version":
        .spec.template.metadata.annotations["liken.sh/os-version"]}}}}}' "${system[@]}" &
record leases '{spec: (.spec | {holderIdentity, renewTime, leaseTransitions})}' -n liken-system &
wait -n
