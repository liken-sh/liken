#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "${BASH_SOURCE[0]}")"
export PATH="/snap/go/current/bin:/usr/bin:$PATH"
export KUBECONFIG="$PWD/state/identity/kubeconfig"
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
api=https://127.0.0.1:19543
export registry=sqlite-lab-registry
NODES=${NODES:-5}
[[ $NODES == 3 || $NODES == 5 ]] || { echo 'NODES must be 3 or 5' >&2; exit 2; }
mkdir -p state
[[ ! -L state ]] || exit 2

guard() {
    if [[ -f $KUBECONFIG && ! -L $KUBECONFIG && -f state/credential.sha256 ]] &&
        [[ $(sha256sum "$KUBECONFIG") == "$(cat state/credential.sha256)" ]] &&
        grep -Fxq "      server: $api" "$KUBECONFIG" &&
        grep -Fxq 'current-context: sqlite-lab' "$KUBECONFIG" &&
        grep -Fxq "      certificate-authority-data: $(base64 -w0 state/identity/tls/server-ca.crt)" "$KUBECONFIG"; then return 0; fi
    echo 'Refusing an unrecognized lab credential' >&2
    return 1
}

kube() {
    guard || return 1
    local arg
    for arg; do
        case "$arg" in
            --) break ;;
            --kubeconfig*|--server*|-s|"-s="*|--context*|--cluster*|--insecure*|--certificate-authority*|--tls-server-name*) return 2 ;;
        esac
    done
    timeout --foreground -k 5 "${CALL_TIMEOUT:-320}" kubectl --kubeconfig="$KUBECONFIG" --cache-dir="$PWD/state/cache" "$@"
}

# A stale pid file must never select a different process, for example after
# the host restarted. The absolute pidfile argument distinguishes two
# checkouts with identical node names.
owns() {
    local file=$1 name=$2 pid
    [[ -s $file ]] || return 1
    pid=$(<"$file")
    [[ $pid =~ ^[1-9][0-9]+$ && -r /proc/$pid/cmdline ]] || return 1
    grep -zFxq "$name" "/proc/$pid/cmdline" &&
        grep -zFxq "$PWD/$file" "/proc/$pid/cmdline"
}

stop_process() {
    local file=$1 name=$2 sig=${3:-TERM} pid
    [[ -s $file ]] || return 0
    pid=$(<"$file")
    if owns "$file" "$name"; then
        kill -s "$sig" "$pid" || return 1
        if ! waitpid --exited --timeout 20 "$pid"; then
            owns "$file" "$name" && kill -KILL "$pid" || return 1
            waitpid --exited --timeout 5 "$pid" || return 1
        fi
    fi
    rm -f "$file"
}

# A drill runs in its own process group, so this ends its kubectl and its
# copies too. The guests, the switch, and the account have their own sessions.
stop_drill() {
    local file=state/drill.pid pid
    if owns "$file" run.sh; then
        pid=$(<"$file")
        echo "Stopping the drill that runs as $pid"
        touch state/stopped
        kill -KILL -- "-$pid" || return 1
        waitpid --exited --timeout 5 "$pid" || return 1
    fi
    rm -f "$file"
}

start_service() {
    local name=$1 file=state/$1.pid fifo=state/$1.ready line
    [[ ! -s $file ]] || return 1
    rm -f "$fifo"
    mkfifo "$fifo"
    # Opening both ends keeps a failed exec from blocking the reader.
    exec 8<> "$fifo"
    setsid "$PWD/state/workload" "$@" "$PWD/$file" 8>&- >"$fifo" 2>>"state/$name.log" </dev/null &
    echo "$!" > "$file"
    read -r -t 15 line <&8 && [[ $line == ready ]] || { cat "state/$name.log" >&2; return 1; }
    exec 8>&-
    rm -f "$fifo"
}

each_node() { seq 1 "$NODES"; }
