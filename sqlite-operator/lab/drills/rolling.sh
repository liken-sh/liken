#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" rolling; fi
setup
start_watch
kube -n "$system" rollout restart "$ds"
await '' commit
rollout
took rollout
for i in $(each_node); do await "$i" ack; done
finish
