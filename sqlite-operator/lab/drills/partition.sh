#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" partition; fi
[[ $NODES == 5 ]] || { echo 'The 2+3 partition requires NODES=5' >&2; exit 2; }
setup
partition peers 1,2 3,4,5
control 1 conflict
control 4 conflict
await 1
await 4
kube wait node --all --for=condition=Ready --timeout=60s
heal
start_watch
await 4 ack
took heal_to_durable
for i in {1..5}; do caught_up "$i" heal_to_caught_up; done
finish
jq -se '.[0].Rows.partition.Value as $winner | any(.[].Lost[]?; .Key=="partition" and .Value!=$winner)' "$out"/node-*.json >/dev/null
