#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" agent; fi
setup
remove_agent "$NODES"
await "$NODES"
no_ack "$NODES" 300
await "$NODES"
start_watch
restore_agent
await "$NODES" ack 300
took agent_to_durable
finish
