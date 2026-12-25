#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" cuts; fi
setup
for ((n=0;n<${CUTS:-100};n++)); do
    i=$((n%NODES+1))
    echo "Power cut $((n+1)) on node-$i"
    power_write "$i"
done
await 1 ack
finish
