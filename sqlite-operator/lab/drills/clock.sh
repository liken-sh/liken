#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" clock; fi
setup
for direction in -1 +1; do
    clock_shift "$NODES" "$direction"
    clock_reset
    start_watch
    await "$NODES" ack
    took clock_to_durable
done
finish
