#!/usr/bin/env bash
# A producer can stay quiet forever after the matching line, even when
# grep has closed the pipe. Stop it on every exit from the subshell.
stop_watch() {
	kill "$1" 2>/dev/null || true
	wait "$1" 2>/dev/null || true
}

watch_match() (
	local seconds="$1" pattern="$2" stream pid
	shift 2
	exec {stream}< <(exec timeout --kill-after=2 "$seconds" "$@")
	pid=$!
	trap 'stop_watch "$pid"' EXIT
	grep -qE -- "$pattern" <&"$stream"
)

# kubectl prints the current Events and watches from the resource version
# of that list. YAML can fold a message across two lines inside a match.
wait_for_event() {
	local namespace="$1" pattern="$2" selector="${3:-}"
	if watch_match "$EVENT_DEADLINE" "$pattern" "$KUBECTL" get events -n "$namespace" \
		--watch --field-selector="$selector" -o jsonpath='{.reason} {.message}{"\n"}'; then
		echo "$namespace reported $pattern"
		return 0
	fi
	echo "$namespace had no Event matching $pattern within ${EVENT_DEADLINE}s" >&2
	kube get events -n "$namespace" --sort-by=.lastTimestamp >&2 || true
	return 1
}
