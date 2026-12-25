#!/usr/bin/env bash
# Sourced by run.sh after the credential check.
# shellcheck disable=SC2154,SC2034,SC2016
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" kill-repair; fi
rows=${ROWS:-20000}
[[ $rows =~ ^[1-9][0-9]{2,4}$ ]] || { echo 'ROWS must be 100 to 99999' >&2; exit 2; }
# Two other durable nodes have to hold the rows before the disk of node 2 can go.
durable=3
setup
# With a few rows, the agent reads the damaged file too fast for a kill. With
# 90,000, reading all of them at the end takes the memory of a whole guest.
CALL_TIMEOUT=300 kube -n "$ns" exec "$(pod "$ns" app=writers 2)" -- /workload import "$rows" 500
control 2 marker
await 2 ack
on_all pause
control 2 checkpoint
unmount_copy 2
copy_condition 2 SafeToRemove=True 300
damage_index 2
follow_copy 2
# Kill the agent when it has reported the damage, when the damaged file is
# aside, when the agent has that file open, and one second into the read. A
# condition or an Event arrives too late for that, so this looks for the line of
# the log and for the file all the time. Only a kill between the start and the
# end of the repair is a hit.
slow_agent 2 20
with_agent 2 '
    # A power cut leaves zeros in a log, and grep then takes it for binary.
    logs() { cat /proc/1/root/var/log/pods/liken-system_sqlite-operator-node-*/agent/*.log | grep -aF "$1"; }
    # The agent finds the damage when it opens the file after the power cut, or later
    # in the check of the table.
    found() { logs "$1" | grep -aqE "Opening a copy again after an error.*file is damaged|check of the indexes did not pass.*Damaged"; }
    aside() { ls -d "/disk/sqlite/kept/"*".$1.unread" >/dev/null 2>&1; }
    reading() { ls -l "/proc/$found/fd" 2>/dev/null | grep -q "/kept/.*$1.unread"; }
    later() { reading "$1" && sleep 1 && reading "$1"; }
    ended() { logs "$1" | grep -aq "Read a damaged file"; }
    began=
    echo armed
    find_agent
    for moment in found aside reading later; do
        until "$moment" "$1"; do
            if ended "$1"; then echo "late $moment"; exit; fi
            [ -d "/proc/$found" ] || find_agent
            sleep 0.02
        done
        kill -KILL "$found" 2>/dev/null || { echo "gone $moment"; find_agent; continue; }
        # A process that ends still looks like the agent for a moment.
        while [ -d "/proc/$found" ]; do sleep 0.02; done
        # The kubelet removes older logs of a container.
        if logs "$1" | grep -aq "Repairing a damaged file"; then began=true; fi
        if ended "$1"; then echo "late $moment"; exit; fi
        if [ -n "$began" ]; then echo "hit $moment"; else echo "before $moment"; fi
        find_agent
    done
' "$uid" > "$out/kills.txt" &
kills=$!
retry 30 grep -qx armed "$out/kills.txt"
restore_agent
retry 180 grep -q ' found$' "$out/kills.txt"
unslow_agent
start_watch
version=$(copy_version 2)
wait "$kills" || { cat "$out/kills.txt" >&2; exit 1; }
cat "$out/kills.txt"
took kills
retry 300 copy_event 2 CopyDamaged
took kill_to_read
# With another text in the log, "late" above could not tell that it was late.
instrument 2 sh -c 'cat /proc/1/root/var/log/pods/liken-system_sqlite-operator-node-*/agent/*.log' > "$out/agents.log"
grep -aF "$uid" "$out/agents.log" | grep -aqF 'Read a damaged file' || { echo 'The agent does not log: Read a damaged file' >&2; exit 1; }
unsafe_since "$version" first
clock_reset
# The check found an index without the key of a whole row, and no program wrote
# past the triggers.
if copy_event 2 WrittenWithoutTriggers; then echo 'The agent judged rows through a damaged index' >&2; exit 1; fi
copy_condition 2 Damaged=False 180
copy_condition 2 SafeToRemove=True 300
unfollow
writer_back 2
on_all resume
await 2 ack
finish
jq -se --argjson rows "$rows" 'all(.[]; .Rows.marker.Value=="sqlite-lab-bit-marker-314159"
    and ([.Rows|keys[]|select(startswith("import-"))]|length==$rows))' "$out"/node-*.json
if ! grep -q '^hit ' "$out/kills.txt"; then
    echo 'No kill came between the start and the end of the repair, so this run shows nothing about it' >&2
    exit 75
fi
