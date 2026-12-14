#!/usr/bin/env bash
# Keep a separate, bounded process group for each member of the lab.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${logs:?set logs to the absolute directory for this run}"
[[ $logs = /* && -d $logs ]] || exit 2
action=${1:?start, stop or cut}
name=${2:?node-1 through node-5 or serve or record}
case $name in
    node-[1-5]) cmd=(make -C dev-cluster run NODE="$name" FIRMWARE="${firmware:?}" BOOT=disk CONSOLE=stdio) ;;
    serve) cmd=(make serve) ;;
    record) cmd=(dev-cluster/record.sh) ;;
    *) exit 2 ;;
esac
pidfile="$logs/$name.pid"
case $action in
    start)
        if [[ -f $pidfile ]]; then
            echo "Check the running $name in $pidfile before starting it again." >&2
            exit 1
        fi
        # A new session keeps TERM confined to this make and its descendants.
        # The timeout still applies if the terminal running the drill closes.
        setsid timeout -k 20s 2h "${cmd[@]}" </dev/null >>"$logs/$name.log" 2>&1 &
        echo $! >"$pidfile"
        ;;
    stop|cut)
        [[ -f $pidfile ]] || exit 0
        pid=$(<"$pidfile")
        [[ $pid =~ ^[1-9][0-9]+$ ]] || exit 2
        if kill -0 -- "-$pid" 2>/dev/null; then
            # A stale PID must never stop another session's lab.
            [[ $(readlink "/proc/$pid/cwd") = "$PWD" &&
               $(readlink "/proc/$pid/fd/1") = "$logs/$name.log" ]] || {
                echo "Cannot verify ownership of $name group $pid" >&2
                exit 1
            }
            signal=TERM
            [[ $action != cut ]] || signal=KILL
            kill "-$signal" -- "-$pid"
            timeout 25s pidwait -g "$pid" || [[ $? == 1 ]]
        fi
        rm -- "$pidfile"
        ;;
    *) exit 2 ;;
esac
