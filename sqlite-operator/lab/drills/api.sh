#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" api; fi
setup
# All remote machines lose the sole API endpoint. The host and
# node-1 itself still have access, as does the separate account.
start=$SECONDS
partition api 1 "$(seq -s, 2 "$NODES")"
await 2
power_cut "$NODES"
guest "$NODES" run
off=
console "$NODES" 'liken: hello|Linux version'
await 2
if ((SECONDS-start<600)); then hold "$((600-SECONDS+start))"; fi
await 2
heal
start_watch
ready "$NODES"
await "$NODES" commit 300
took heal_to_commit
await 2 ack
# The API server reaches a kubelet through a connection that the node opens. After
# the cut, that one can come later than the node's Ready.
for i in $(each_node); do CALL_TIMEOUT=10 retry 180 instrument "$i" true; done
took heal_to_exec
finish
