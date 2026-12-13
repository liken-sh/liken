#!/usr/bin/env bash
# Git renames a lock file into refs/heads on a push. Deleting a packed
# branch can replace packed-refs instead. Check Git once both watches are
# ready, so a push during the first check queues another check.
wait_for_ref() (
	local seconds="$1" stream pid line
	shift
	exec {stream}< <(LC_ALL=C exec timeout --kill-after=2 "$seconds" \
		inotifywait --monitor --event moved_to,delete --format changed \
		"$FORGE/refs/heads" "$FORGE" 2>&1)
	pid=$!
	trap 'stop_watch "$pid"' EXIT
	while IFS= read -r line <&"$stream"; do
		case "$line" in
		'Setting up watches.') continue ;;
		'Watches established.'|changed) "$@" && return 0 ;;
		*) echo "$line" >&2 ;;
		esac
	done
	return 1
)

has_content() {
	git -C "$FORGE" show "$1:$2" 2>/dev/null | grep -xF -- "$3" >/dev/null
}

wait_for_content() {
	local branch="$1" path="$2" want="$3" deadline="$4"
	if wait_for_ref "$deadline" has_content "$branch" "$path" "$want"; then
		echo "$branch has $want in $path"
		return 0
	fi
	echo "$branch did not hold $want in $path within ${deadline}s" >&2
	git -C "$FORGE" log --oneline -5 --all >&2 || true
	driver_log | tail -n 40 >&2
	return 1
}

on_forge() {
	git -C "$FORGE" show-ref --quiet --verify "refs/heads/$1"
}

branch_state() {
	if on_forge "$1"; then
		[ "$2" = there ]
	else
		[ "$?" -eq 1 ] && [ "$2" = gone ]
	fi
}

wait_for_branch() {
	local branch="$1" state="$2" deadline="$3"
	if wait_for_ref "$deadline" branch_state "$branch" "$state"; then
		echo "$branch is $state on the forge"
		return 0
	fi
	echo "$branch was not $state within ${deadline}s" >&2
	git -C "$FORGE" for-each-ref --format='%(refname:short)' refs/heads/ >&2 || true
	driver_log | tail -n 40 >&2
	return 1
}
