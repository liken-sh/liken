#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" recreate; fi
setup
control 1 marker
old=$uid
start_watch
kube -n "$ns" delete ds writers --cascade=foreground --timeout=300s
kube -n "$ns" delete databases.sqlite.liken.sh ledger --timeout=300s
took delete
stop_process state/account.pid account
start_account replacement
database
[[ $uid != "$old" ]]
writers
finish
jq -e '.Rows.marker==null' "$out/node-1.json"
