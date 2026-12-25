#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" rotate-ca; fi
# The rollout may have a quarter of the nodes, rounded up, without an agent. On
# fewer than five nodes, the node that is away takes that place, and the
# restart of the others waits for it.
[[ $NODES == 5 ]] || { echo 'rotate-ca requires NODES=5' >&2; exit 2; }
add_probe
setup

# rotate follows the guide "The CA was compromised" while the last node is
# away. The first argument names the times.
rotate() {
    local began i
    old_authority=$(authority 1)
    old_credentials=$(in_probe 2 show "$tls/credentials.pem" </dev/null)
    # Without this, a refusal later could have another cause.
    present probe 1
    case $1 in
        off) power_cut "$NODES" ;;
        isolated) partition api 1 "$NODES" ;;
    esac
    began=$(date +%s)
    start_watch
    replace_ca
    for i in 1 2 3 4; do retry 600 renewed "$i" "$replaced"; done
    took "$1_agents_restarted"
    for i in 1 2 3 4; do
        [[ $(authority "$i") != "$old_authority" ]]
        await "$i" ack
    done
    took "$1_links_back"
    # The leaf of the old CA opens no link any more.
    for i in 1 3 4; do present refused "$i"; done
    writes_went_on "$1" "$began" node-1 node-2 node-3 node-4
    new_authority=$(authority 1)
}

# Nobody does anything for the node that comes back.
joined() {
    await "$NODES" ack 600
    took "$1_node_joined"
    # The tunnel of k3s to a node comes back some seconds after the API server.
    CALL_TIMEOUT=10 retry 120 instrument "$NODES" true
    caught_up "$NODES" "$1_node_caught_up"
    [[ $(authority "$NODES") == "$new_authority" ]]
    present refused "$NODES"
}

# A node that was off gets a new certificate as it starts, because the kubelet
# keeps the files of a pod in memory.
rotate off
restart
joined off

# A node that is away only from the API server runs on with its old
# certificate. It still writes, and no other node accepts it.
isolated=$(date +%s)
rotate isolated
no_ack "$NODES" 30
await "$NODES"
heal
start_watch
joined isolated
writes_went_on isolated_node "$isolated" "node-$NODES"
rm state/ca-changed
finish
