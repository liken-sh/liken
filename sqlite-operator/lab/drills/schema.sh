#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" schema; fi
setup
power_cut "$NODES"
start_watch
kube -n "$ns" patch databases.sqlite.liken.sh ledger --type=merge -p \
    '{"spec":{"schema":"CREATE TABLE edits (id TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL, extra INTEGER NOT NULL DEFAULT 0);"}}'
await 1 extra
took schema_applied
restart
await "$NODES" extra
took boot_to_new_schema
finish
jq -e 'any(.Rows[]; .Extra==1)' "$out/node-$NODES.json"
