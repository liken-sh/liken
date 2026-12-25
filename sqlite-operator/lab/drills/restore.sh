#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" restore; fi
setup
snapshot "$NODES"
await "$NODES" ack
before=$(jq -r '.Row.Site' "$out/event.json")
restore "$NODES"
jq -e --arg before "$before" '(.Row.Site|tostring)!=$before' "$out/event.json"
caught_up "$NODES"
finish
