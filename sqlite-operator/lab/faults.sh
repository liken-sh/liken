#!/usr/bin/env bash
# shellcheck source=scenario.sh
source "$(dirname "${BASH_SOURCE[0]}")/scenario.sh"
source certificates.sh
namespace_created=false; off=""; frozen=""; filled=""; skew=""; cordoned=""; removed=""; short=false
slowed=""; failing=""; followed=""; future=""

link() {
    curl --unix-socket state/link.sock -fsS --max-time 5 http://localhost/ "$@"
}
partition() {
    link --data "{\"Mode\":\"$1\",\"Left\":[$2],\"Right\":[$3]}"
}
heal() {
    local count
    count=$(link)
    partition clear '' ''
    [[ $count =~ ^[1-9][0-9]*$ ]] || { echo 'No matching packets during fault' >&2; return 1; }
}

# remove_agent leaves the pod of a node without its agent. A pod image is
# mutable, so this keeps its plugin, mounts and all open handles of the app.
remove_agent() {
    local target
    target=$(pod "$system" "$label" "$1")
    original=$(kube -n "$system" get pod "$target" -o json |
        jq -ec '{spec:{containers:[.spec.containers[]|select(.name=="agent" and .command==null)|{name,image}]}}|select(.spec.containers|length==1)')
    removed=$target
    kube -n "$system" patch pod "$target" --type=strategic -p \
        '{"spec":{"containers":[{"name":"agent","image":"lab.registry:19550/workload:dev"}]}}'
    kube -n "$system" wait "pod/$target" --timeout=180s \
        --for='jsonpath={.status.containerStatuses[?(@.name=="agent")].image}=lab.registry:19550/workload:dev'
}
restore_agent() {
    kube -n "$system" patch pod "$removed" --type=strategic -p "$original" || return 1
    removed=
}

# with_agent runs a script in a guest, with the function agent, which prints
# the process of the agent. The argument of that is /workload while the agent is
# removed. /proc/1/root is the file system of the machine.
with_agent() {
    local node=$1 script=$2
    shift 2
    # The end of kubectl exec does not end a script in the guest.
    # shellcheck disable=SC2016 # Expanded inside the guest.
    instrument "$node" timeout 310 sh -ec '
        agent() {
            for p in /proc/[0-9]*; do
                [ "$(tr "\0" " " 2>/dev/null <"$p/cmdline")" != "${1:-/sqlite-operator} agent " ] || { echo "${p#/proc/}"; return; }
            done
            return 1
        }
        # The search takes longer than a step of the agent, so a script that has
        # to be quick does it before.
        find_agent() { until found=$(agent); do sleep 0.1; done; }
'"$script" sh "$@"
}

# slow_agent gives the pod of a removed agent a small part of a CPU, 3 % or the
# second argument, so that a script can act between two steps of the agent. The
# limit is on the pod, so it stays when the container starts again.
slow_agent() {
    slowed=$1
    # shellcheck disable=SC2016 # Expanded inside the guest.
    with_agent "$1" '
        group=$(cut -d: -f3 "/proc/$(agent /workload)/cgroup")
        echo "$1 100000" > "/proc/1/root/sys/fs/cgroup${group%/*}/cpu.max"
    ' "$((${2:-3}*1000))"
}
# The agent can be between two starts, so this looks for the plugin.
unslow_agent() {
    # shellcheck disable=SC2016 # Expanded inside the guest.
    instrument "$slowed" sh -ec '
        for p in /proc/[0-9]*; do
            [ "$(tr "\0" " " 2>/dev/null <"$p/cmdline")" = "/sqlite-operator plugin " ] || continue
            group=$(cut -d: -f3 "$p/cgroup")
            echo "max 100000" > "/proc/1/root/sys/fs/cgroup${group%/*}/cpu.max"
        done
    ' || return 1
    slowed=
}

# damage_index makes a damage that opening the file does not show, and leaves
# the node without its agent. The first check of the indexes comes an hour
# after the copy was made, so the clock of the node goes two hours ahead.
damage_index() {
    remove_agent "$1"
    freeze "$1"
    power_cut "$1"
    frozen=
    timeout --foreground 120 bash flip.sh "state/node-$1/data.raw" "$out" "$uid" index
    guest "$1" run
    off=
    ready "$1"
    CALL_TIMEOUT=10 retry 180 with_agent "$1" 'agent /workload'
    skew=$1
    future=$1
    instrument "$1" date -u -s "@$(($(date +%s)+7200))"
}
# new_agent replaces the pod of the agent when the clock is right again. The
# kubelet counts the attempts of a container from the one with the latest time,
# so an agent that started in the future blocks the next one. A new pod begins to
# count again, and has the image and the CPU that it should have.
new_agent() {
    kube -n "$system" delete pod "$(pod "$system" "$label" "$1")" --timeout=120s || return 1
    future=
    removed=
    slowed=
    retry 120 agent_ready "$1"
}
agent_ready() {
    kube -n "$system" wait "pod/$(pod "$system" "$label" "$1")" --for=condition=Ready --timeout=60s
}

# fail_disk makes the data disk of a running guest answer with an I/O error: to
# each read of one sector, or to each flush. well_disk ends that.
fail_disk() {
    local rule='{"event":"none","iotype":"flush","errno":5}'
    if [[ $2 == read ]]; then rule='{"event":"none","iotype":"read","errno":5,"sector":'$3'}'; fi
    failing=$1
    touch "state/node-$1/failing"
    state/workload qmp "state/node-$1/qmp.sock" \
        '{"execute":"blockdev-add","arguments":{"driver":"blkdebug","node-name":"failing","image":"data-file","inject-error":['"$rule"']}}' \
        '{"execute":"blockdev-reopen","arguments":{"options":[{"driver":"raw","node-name":"data","file":"failing","cache":{"direct":true}}]}}'
}
well_disk() {
    state/workload qmp "state/node-$1/qmp.sock" \
        '{"execute":"blockdev-reopen","arguments":{"options":[{"driver":"raw","node-name":"data","file":"data-file","cache":{"direct":true}}]}}' \
        '{"execute":"blockdev-del","arguments":{"node-name":"failing"}}' || return 1
    rm -f "state/node-$1/failing"
    failing=
}

# follow_copy records each write of a DatabaseCopy. unsafe_since requires that
# there was one after a resourceVersion, and that none of them says that the
# disk of the copy can go. With "first", only the first one counts.
follow_copy() {
    guard
    timeout -k 5 1500 kubectl --kubeconfig="$KUBECONFIG" --cache-dir="$PWD/state/cache" -n "$ns" \
        get "databasecopies.sqlite.liken.sh/ledger-node-$1" -w -o json > "$out/copy.json" 2> "$out/copy.err" &
    followed=$!
}
unfollow() {
    kill "$followed" 2>/dev/null || true
    wait "$followed" 2>/dev/null || true
    followed=
}
copy_version() {
    kube -n "$ns" get "databasecopies.sqlite.liken.sh/ledger-node-$1" -o jsonpath='{.metadata.resourceVersion}'
}
# unsafe_unmounted requires that SafeToRemove is False after unmount_copy, and
# prints the reason. It is NotHeldElsewhere for a copy that is still open, and
# that of the disk for a copy that cannot open.
unsafe_unmounted() {
    kube -n "$ns" get "databasecopies.sqlite.liken.sh/ledger-node-$1" -o json |
        jq -er '.status.conditions[]|select(.type=="SafeToRemove" and .status=="False" and .reason!="Mounted")|.reason'
}

unsafe_since() {
    jq -es --argjson from "$1" --arg which "${2:-all}" '
        map(select((.metadata.resourceVersion|tonumber) > $from))
        | if $which=="first" then .[:1] else . end
        | map(.status.conditions[]? | select(.type=="SafeToRemove"))
        | length>0 and all(.[]; .status=="False")' "$out/copy.json" >/dev/null ||
        { echo 'SafeToRemove was True for a damaged copy, or nothing reported it' >&2; return 1; }
}

power_cut() {
    owns "state/node-$1/qemu.pid" "sqlite-lab-$1" || return 1
    off=$1
    stop_guest "$1" KILL
}
restart() {
    start_watch
    guest "$off" run || return 1
    local i=$off
    off=
    ready "$i"
    await "$i" commit 300
    took boot_to_commit
}
# caught_up counts from the start of the guest when it follows restart.
caught_up() {
    control "$1" catchup || return 1
    took "${2:-boot_to_caught_up}"
}
power_write() {
    await "$1"
    power_cut "$1"
    restart
}
freeze() {
    frozen=$1
    instrument "$1" fsfreeze -f /disk
}
thaw() {
    instrument "$frozen" fsfreeze -u /disk || return 1
    frozen=
}

snapshot() {
    freeze "$1"
    timeout --foreground 90 cp --reflink=auto --sparse=always "state/node-$1/data.raw" "$out/baseline.raw"
    timeout --foreground 60 sync "$out/baseline.raw"
    thaw
}
restore() {
    power_cut "$1"
    # A drill can stop at any time, and half a disk would not start again.
    timeout --foreground 90 cp --reflink=auto --sparse=always "$out/baseline.raw" "state/node-$1/data.new"
    mv "state/node-$1/data.new" "state/node-$1/data.raw"
    restart
}

fill() {
    filled=$1
    # shellcheck disable=SC2016 # Expanded inside the guest.
    instrument "$1" sh -ec '
        test "$(findmnt -n -o SOURCE -T /disk)" = /dev/vdd1
        test ! -e /disk/lab-fill
        # Allocate extents without sending gigabytes through the page cache.
        free=$(df --output=avail -B1 /disk | tail -1)
        fallocate -l "$((free-8388608))" /disk/lab-fill
        # The agent can give up its reserve while this runs, so the size has a
        # limit. Without it, this would fill the space of the reserve too.
        free=$(df --output=avail -B1 /disk | tail -1)
        dd if=/dev/zero of=/disk/lab-tail bs=64K count="$((free/65536+1))" conv=fsync 2>/tmp/error ||
            grep "No space left" /tmp/error
    '
}
# The agent gives up its reserve when the disk is full, so that programs can
# go on. This takes the reserve too.
fill_reserve() {
    # shellcheck disable=SC2016 # Expanded inside the guest.
    instrument "$filled" sh -ec '
        if dd if=/dev/zero of=/disk/lab-reserve bs=64K count=65536 conv=fsync 2>/tmp/error; then exit 1; fi
        grep "No space left" /tmp/error
        sync -f /disk/lab-reserve # A power cut must not make room again.
    '
}
unfill() {
    instrument "$filled" rm -f /disk/lab-fill /disk/lab-tail /disk/lab-reserve || return 1
    filled=
}

clock_shift() {
    skew=$1
    local target
    target=$(date -u -d "$2 year" +%s)
    instrument "$1" date -u -s "@$target"
    await "$1" insert 45
    # Check the SQLite stamp too, in case NTP corrected the guest.
    jq -e --argjson target "$target" '(.Row.At/1000-$target)|fabs < 60' "$out/event.json" >/dev/null
}
clock_reset() {
    if ! instrument "$skew" date -u -s "@$(date +%s)"; then
        power_cut "$skew" || return 1
        restart || return 1
    fi
    skew=
    if [[ -n $future ]]; then new_agent "$future"; fi
}

# repair brings the fleet back to the state in which a drill starts. It knows
# nothing about the drill that stopped, so it undoes what any drill can leave.
repair() {
    local i ns pod
    stop_process state/account.pid account
    partition clear '' ''
    for i in $(each_node); do
        if ! owns "state/node-$i/qemu.pid" "sqlite-lab-$i"; then
            rm -f "state/node-$i/qemu.pid" "state/node-$i/data.new"
            guest "$i" run
        elif [[ -e state/node-$i/failing ]]; then
            power_cut "$i"
            guest "$i" run
            off=
        fi
        ready "$i"
    done
    if [[ -n $(kube get ds/instruments --ignore-not-found -o name) ]]; then
        for i in $(each_node); do
            # After a boot, the API still has the status that the pod had before.
            CALL_TIMEOUT=10 retry 120 instrument "$i" true
            # shellcheck disable=SC2016 # Expanded inside the guest.
            with_agent "$i" '
                kill -CONT "$(agent)" 2>/dev/null || true
                fsfreeze -u /disk 2>/dev/null || true
                rm -rf /disk/lab-fill /disk/lab-tail /disk/lab-reserve /disk/lab-plain
                off=$(($(date +%s)-$1))
                if [ "$off" -gt 60 ] || [ "$off" -lt -60 ]; then date -u -s "@$1"; fi
            ' "$(date +%s)"
            slowed=$i
            unslow_agent
            kube uncordon "node-$i"
        done
    fi
    # The agent drill changes the image of one pod, whose agent then cannot be
    # ready. So this comes before anything that waits for the agents.
    for pod in $(kube -n "$system" get pods -l "$label" -o json |
        jq -r '.items[]|select(any(.spec.containers[]; .name=="agent" and (.image|contains("/workload:"))))|.metadata.name'); do
        kube -n "$system" delete pod "$pod" --timeout=120s
    done
    for ns in $(kube get namespaces -o name | sed -n 's|^namespace/\(sqlite-run-[0-9]*\)$|\1|p'); do
        kube delete namespace "$ns" --ignore-not-found --timeout=300s
    done
    kube label node --all lab.sqlite.liken.sh/durable-
    if [[ -n $(kube -n "$system" get "$ds" --ignore-not-found -o name) ]]; then reset_certificate; fi
    rm -f state/dirty
}

# Undo only changes owned by this drill. The evidence trap runs first.
undo() {
    local result=0 i
    partition clear '' '' || result=1
    if [[ -n $followed ]]; then unfollow; fi
    # A file system stops all writes after an error of the disk, until the next
    # start.
    if [[ -n $failing ]]; then
        power_cut "$failing" && guest "$failing" run && ready "$failing" || result=1
        off=
        failing=
        skew= # The start took the time of the host.
        if [[ -n $future ]]; then new_agent "$future" || result=1; fi
    fi
    if [[ -n $frozen ]]; then thaw || result=1; fi
    if [[ -n $filled ]]; then unfill || result=1; fi
    if [[ -n $skew ]]; then clock_reset || result=1; fi
    for i in $cordoned; do kube uncordon "node-$i" || result=1; done
    if [[ -n $removed ]]; then restore_agent || result=1; fi
    if [[ -n $slowed ]]; then unslow_agent || result=1; fi
    if [[ -n $off && ${retired:-false} != true ]]; then
        guest "$off" run && ready "$off" || result=1
        off=
    fi
    # This waits for the agents of every node.
    if [[ $short == true || -e state/ca-changed ]]; then reset_certificate || result=1; fi
    if [[ $namespace_created == true ]]; then
        kube delete namespace "$ns" --ignore-not-found --timeout=300s || result=1
    fi
    if [[ -n $off ]]; then guest "$off" run && ready "$off" || result=1; fi
    if [[ $namespace_created == true ]]; then
        kube label node --all lab.sqlite.liken.sh/durable- || result=1
    fi
    stop_process state/account.pid account || result=1
    return "$result"
}
