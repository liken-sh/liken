#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" fill; fi
# The last machine has never held this UID. Keep it out until there is
# a durable row that no other writer will update.
active=$((NODES-1))
power_cut "$NODES"
kube delete node "node-$NODES" --timeout=120s
setup
control 1 marker
active=$NODES
restart
caught_up "$NODES"
finish
jq -e '.Rows.marker.Value=="sqlite-lab-bit-marker-314159"' "$out/node-$NODES.json"
