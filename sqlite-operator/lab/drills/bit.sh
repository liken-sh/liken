#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" bit; fi
setup
on_all pause
control 2 marker
# The agent computes the checksum of a new row up to a second after the commit,
# and nothing announces it. Damage before that cannot be found, as the page
# promises-and-limits says, so it is not what this drill looks for.
hold 3
control 2 checkpoint
freeze 2
power_cut 2
frozen=
timeout --foreground 120 bash flip.sh state/node-2/data.raw "$out" "$uid" value
restart
# The scrub of the agent finds the row, and nothing announces it to a script.
repaired() { (($(metric 2 sqlite_damaged_rows_found_total) > 0 && $(metric 2 sqlite_damaged_rows) == 0)); }
retry 120 repaired
took boot_to_repair
on_all resume
await 2 ack
finish
jq -e '.Rows.marker.Value=="sqlite-lab-bit-marker-314159"' "$out/node-2.json"
