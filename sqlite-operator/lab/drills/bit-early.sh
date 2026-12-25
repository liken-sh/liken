#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" bit-early; fi
setup
on_all pause
# The other durable node has the rows. If this one has no checksum of a row yet,
# only the other nodes can tell what is right. The log says how many such rows
# there were. With several rows, the right contents cannot win on every row by
# chance.
#
# The freeze waits in the guest for the empty log, so that the power goes
# milliseconds after the last durable answer.
# shellcheck disable=SC2016 # Expanded inside the guest.
instrument 2 timeout 60 sh -ec '
    log=/disk/sqlite/copies/$1/database.sqlite-wal
    test -s "$log"
    echo armed
    while [ -s "$log" ]; do :; done
    fsfreeze -f /disk
' sh "$uid" > "$out/armed.txt" &
freezer=$!
retry 20 grep -qx armed "$out/armed.txt"
frozen=2
CALL_TIMEOUT=20 control 2 'early?rows=8' &
writer=$!
wait "$freezer"
power_cut 2
frozen=
wait "$writer" || true # The power cut can take its answer.
timeout --foreground 180 bash flip.sh state/node-2/data.raw "$out" "$uid" early
restart
on_all resume
await 2 ack
finish
for i in $(seq 1 "$NODES"); do
    jq -r --arg node "node-$i" '[.Rows|to_entries[]|select(.key|startswith("early-"))]
        | "\($node): right \([.[]|select(.value.Value=="sqlite-lab-\(.key)-314159")]|length), wrong \([.[]|select(.value.Value!="sqlite-lab-\(.key)-314159")]|length)"' "$out/node-$i.json"
done
jq -se 'all(.[]; .Rows as $rows | all(range(1;9); $rows["early-\(.)"].Value=="sqlite-lab-early-\(.)-314159"))' "$out"/node-*.json
