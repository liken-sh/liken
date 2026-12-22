#!/usr/bin/env bash
# Checks the image of the sky server: its notices, the readiness command
# that a startup probe runs, a question over the socket from another user,
# and a clean stop.
#
# Usage: sky.sh <image>
set -euo pipefail

image=$1
root=$(cd "$(dirname "$0")/../../.." && pwd)

bash "$root/notices/check.sh" "$image" \
	usr/share/doc/rust/COPYRIGHT-library.html

# The directory stands in for the emptyDir that a pod shares. The kubelet
# gives an emptyDir the same mode.
run=$(mktemp -d)
chmod 0777 "$run"
id=$(docker run --detach --network none --read-only --cap-drop ALL --volume "$run:/run/sky" "$image")
trap 'docker rm --force "$id" >/dev/null; rm -rf "$run"' EXIT

for _ in $(seq 50); do
	if docker exec "$id" /sky ready 2>/dev/null; then
		break
	fi
	sleep 0.1
done
docker exec "$id" /sky ready

answer=$(curl --fail --silent --show-error --unix-socket "$run/sky.sock" http://sky/night --data \
	'{"time": "2026-12-22T03:00:00Z", "site": {"latitudeDegrees": 43.9317, "longitudeDegrees": 5.7133}}')
echo "$answer"
grep -q '"end":"2026-12-22T07:08:5' <<<"$answer"

docker stop "$id" >/dev/null
status=$(docker inspect --format '{{.State.ExitCode}}' "$id")
if [ "$status" -ne 0 ]; then
	echo "$image: the server exited with $status after SIGTERM, want 0" >&2
	exit 1
fi
