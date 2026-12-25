#!/usr/bin/env bash
# The certificates of the agents, for the drills that change them.
# shellcheck disable=SC2154,SC2034 # Set by scenario.sh and run.sh, and read by faults.sh.
tls=/run/peer-tls

# add_probe puts a container with the lab's program beside each agent. Only the
# pods of the agents may connect to an agent, and only they have a leaf.
add_probe() {
    local patch
    short=true
    patch=$(jq -nc --arg tls "$tls" '{spec:{template:{spec:{containers:[{
        name:"probe", image:"lab.registry:19550/workload:dev", imagePullPolicy:"Always", args:["idle"],
        volumeMounts:[{name:"peer-tls",mountPath:$tls,readOnly:true}]
    }]}}}}')
    kube -n "$system" patch "$ds" --type=strategic -p "$patch"
    rollout
}

in_probe() {
    local p
    p=$(pod "$system" "$label" "$1") || return 1
    shift
    kube -n "$system" exec -i "$p" -c probe -- /workload "$@"
}

# leaf_of prints the leaf that the agent of a node serves, as another agent
# sees it.
leaf_of() {
    local from=1 ip
    if [[ $1 == 1 ]]; then from=2; fi
    ip=$(address "$1") || return 1
    in_probe "$from" probe "$ip:8443" "$tls/credentials.pem" "$tls/ca.pem" "node-$1.sqlite-peer" </dev/null
}
address() {
    local p
    p=$(pod "$system" "$label" "$1") || return 1
    kube -n "$system" get pod "$p" -o jsonpath='{.status.podIP}'
}
authority() { leaf_of "$1" | jq -er .Authority; }

# present shows the agent of a node an earlier leaf of node 2, from the pod of
# node 2. The first argument is probe, which it accepts, or refused.
present() {
    local ip
    ip=$(address "$2") || return 1
    printf '%s\n' "$old_credentials" | in_probe 2 "$1" "$ip:8443" - "$tls/ca.pem" "node-$2.sqlite-peer"
}

# A pod of the agent is new when it was created at or after a time.
renewed() {
    kube -n "$system" get pods -l "$label" --field-selector="spec.nodeName=node-$1" -o json |
        jq -e --arg since "$2" 'any(.items[]; .metadata.deletionTimestamp==null and .metadata.creationTimestamp>=$since and
            any(.status.conditions[]?; .type=="Ready" and .status=="True"))' >/dev/null
}

told() {
    kube -n "$system" get events --field-selector=reason=CACompromiseRestartPods,involvedObject.name=sqlite-peer-ca -o json |
        jq -r '.items[].message' | sort
}
told_again() { [[ -n $(comm -13 <(echo "$1") <(told)) ]]; }

# replace_ca does what the guide says after a compromise of the CA. The time in
# the message of the operator is the time from which pods have a new leaf.
replace_ca() {
    local before
    touch state/ca-changed
    before=$(told)
    kube -n "$system" annotate secret sqlite-peer-ca sqlite.liken.sh/compromised=true
    retry 120 told_again "$before"
    replaced=$(comm -13 <(echo "$before") <(told) | sed -n 's/.*started before \([^ ]*\) .*/\1/p' | tail -1)
    [[ $replaced =~ ^[0-9]{4}-[0-9-]{5}T[0-9:]{8}Z$ ]]
    echo "The operator replaced the CA at $replaced"
    kube -n "$system" rollout restart "$ds"
}

# operator_with changes the settings of the operator. The previous operator must
# be gone, because it signs with its own.
operator_with() {
    local previous
    previous=$(kube -n "$system" get pods -l app=sqlite-operator -o name)
    short=true
    kube -n "$system" set env deployment/sqlite-operator "$@"
    kube -n "$system" rollout status deployment/sqlite-operator --timeout=300s
    # shellcheck disable=SC2086 # One name for each pod.
    kube -n "$system" wait $previous --for=delete --timeout=120s
}

ca_step() {
    CALL_TIMEOUT=$(($2+20)) kube -n "$system" wait secret/sqlite-peer-ca --timeout="$2s" \
        --for="jsonpath={.metadata.annotations.sqlite\.liken\.sh/ca-step}=$1"
}

# overlap runs the ordinary rotation until every agent has a leaf of the new CA.
# A change of the key type starts it at once. The arguments are more settings.
overlap() {
    local old_authority began i j
    old_authority=$(authority 1)
    old_credentials=$(in_probe 2 show "$tls/credentials.pem" </dev/null)
    began=$(date +%s)
    touch state/ca-changed
    start_watch
    operator_with CA_KEY_TYPE=ECDSAP384 "$@"
    ca_step Publishing 120
    # The operator waits for BUNDLE_PROPAGATION, 10 minutes by default.
    ca_step Retiring 1200
    took new_ca_signs
    start_watch
    kube -n "$system" rollout restart "$ds"
    # An agent with a new leaf still links to one with an old leaf.
    for i in $(each_node); do
        retry 600 renewed_authority "$i" "$old_authority"
        for j in $(each_node); do await "$j" ack; done
    done
    rollout
    took agents_restarted
    present probe 1
    writes_went_on overlap "$began" $(seq -f 'node-%g' 1 "$NODES")
}
renewed_authority() {
    local now
    now=$(authority "$1") && [[ $now != "$2" ]]
}

# writes_went_on requires that SQLite refused no write of the nodes since a time,
# and that none of them was without a commit for more than 30 seconds.
writes_went_on() {
    local name=$1 from=$2
    shift 2
    # The recorder still writes, so the last line can be incomplete.
    head -n -1 "$ledger" > "$out/gaps.ndjson"
    state/workload gaps "$out/gaps.ndjson" "$from" "$(date +%s)" "$@" > "$out/gaps-$name.tsv" || { cat "$out/gaps-$name.tsv" >&2; return 1; }
    awk -F'\t' -v name="$name" '{printf "%s_longest_gap\t%s\n", name, $2}' "$out/gaps-$name.tsv" >> "$out/times.tsv"
    awk -F'\t' '$2>30 {print $1 " committed nothing for " $2 " s"; bad=1} END {exit bad}' "$out/gaps-$name.tsv" >&2
}

# All of these do nothing when no drill changed them.
reset_certificate() {
    kube -n "$system" set env deployment/sqlite-operator CERTIFICATE_LIFETIME- CA_LIFETIME- CA_KEY_TYPE- BUNDLE_PROPAGATION- || return 1
    kube -n "$system" rollout status deployment/sqlite-operator --timeout=300s || return 1
    # shellcheck disable=SC2016 # $patch is a word of the strategic merge.
    kube -n "$system" patch "$ds" --type=strategic \
        -p '{"spec":{"template":{"spec":{"containers":[{"name":"probe","$patch":"delete"}]}}}}' || return 1
    if [[ -e state/ca-changed ]]; then
        # A drill stopped between two CAs. A new one ends every rotation.
        replace_ca || return 1
    fi
    rollout || return 1
    rm -f state/ca-changed
    short=false
}
