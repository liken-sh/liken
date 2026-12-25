#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" lie; fi
setup
snapshot 2
# The synchronous=FULL commit and a durable reply must both happen
# after the last honest flush and before losing the entire suffix.
control 2 marker
await 2 ack
restore 2
caught_up 2
finish
jq -e '.Rows.marker.Value=="sqlite-lab-bit-marker-314159"' "$out/node-2.json"
