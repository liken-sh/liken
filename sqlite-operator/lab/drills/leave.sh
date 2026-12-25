#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" leave; fi
setup
await "$NODES" ack
power_cut "$NODES"
active=$((NODES-1))
retired=true
start_watch
kube delete node "node-$NODES" --timeout=120s
await 1 ack
kube -n "$ns" wait "databasecopies.sqlite.liken.sh/ledger-node-$NODES" --for=delete --timeout=120s
took node_forgotten
finish
# Return the hardware only after the namespace is gone.
