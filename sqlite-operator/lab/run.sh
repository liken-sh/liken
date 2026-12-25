#!/usr/bin/env bash
source "$(dirname "$0")/faults.sh"
source evidence.sh
guard
out=${2:?output directory}
[[ $1 =~ ^[a-z-]+$ && $out =~ ^state/results/run-[0-9]+$ && -d $out ]]
ns=sqlite-$(basename "$out")
[[ $(<state/count) == "$NODES" ]] || { echo "Use NODES=$(<state/count)" >&2; exit 1; }
owns state/switch.pid switch || { echo 'The fleet does not run. Run make up' >&2; exit 1; }
[[ ! -s state/account.pid ]]

complete() {
    local rc=$1
    trap - EXIT INT TERM ERR
    if ((rc && rc!=75)); then capture; fi
    if ! undo; then
        if ((rc==0 || rc==75)); then capture; fi
        rc=1
    else
        rm -f state/dirty
    fi
    exit "$rc"
}
trap 'complete $?' EXIT
set -E
trap 'echo "${BASH_SOURCE[0]}:$LINENO failed: $BASH_COMMAND" >&2' ERR
trap 'exit 124' TERM INT
touch state/dirty
# shellcheck source=/dev/null
source "drills/$1.sh"
