#!/usr/bin/env bash
# The driver renames a fresh file over the old one. Follow the name in
# the pod so we read what the consumer sees, including the initial file.
watch_greeting() {
	local namespace="$1" pod="$2" want="$3" seconds="${4:-$REACH_DEADLINE}" mode="${5:-reach}"
	# The remote timeout ends the file watch even if kubectl disconnects.
	# The outer one also bounds the time to start the exec session.
	timeout -k 2 "$((seconds + 15))" "$KUBECTL" exec -i -n "$namespace" "$pod" -- \
		bash -s -- "$want" "$seconds" "$mode" <<'WATCH'
set -eu
want=$1 seconds=$2 mode=$3
exec 3< <(exec timeout -k 2 "$seconds" tail -n +1 --follow=name /hello/greeting.yaml)
reader=$!
trap 'kill "$reader" 2>/dev/null || true; wait "$reader" 2>/dev/null || true' EXIT
seen=
while IFS= read -r line <&3; do
	[[ $line == 'greeting: '* ]] || continue
	seen=${line#*: }
	if [[ $mode == hold && $seen != "$want" ]]; then
		echo "greeting changed to $seen while waiting for it to stay $want" >&2
		exit 1
	fi
	if [[ $mode == reach && $seen == "$want" ]]; then
		echo "the pod reads $want"
		exit 0
	fi
done
status=0
wait "$reader" || status=$?
trap - EXIT
# Only a complete observation window proves that nothing changed.
if [[ $mode == hold && $status == 124 && $seen == "$want" ]]; then
	echo "the pod still reads $want after ${seconds}s"
	exit 0
fi
echo "expected $want within ${seconds}s, last greeting was ${seen:-missing}, tail exited $status" >&2
exit 1
WATCH
}
