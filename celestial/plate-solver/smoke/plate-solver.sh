#!/usr/bin/env bash
# Checks the image of the plate-solver server: its notices, the readiness
# command that a startup probe runs, a question over the socket from
# another user, and a clean stop. The image has no catalog, so this solves
# nothing.
#
# Usage: plate-solver.sh <image>
set -euo pipefail

image=$1
root=$(cd "$(dirname "$0")/../../.." && pwd)

bash "$root/notices/check.sh" "$image" \
	usr/share/doc/rust/COPYRIGHT-library.html \
	"usr/share/doc/celestial-solver-$(cat "$root/celestial/plate-solver/celestial-solver/VERSION")/CHANGES"

# The directories stand in for the volumes that a pod mounts. The kubelet
# gives an emptyDir the mode of the first.
run=$(mktemp -d)
frames=$(mktemp -d)
chmod 0777 "$run"
chmod 0755 "$frames"

# A frame of 64 x 64 pixels, all 0: a header of 80-character cards that
# fills one block of 2880 bytes, and two blocks of data.
{
	printf '%-80s' 'SIMPLE  =                    T' 'BITPIX  =                    8' \
		'NAXIS   =                    2' 'NAXIS1  =                   64' \
		'NAXIS2  =                   64' 'END'
	printf '%2400s' ''
	head -c 5760 /dev/zero
} >"$frames/dark.fits"

id=$(docker run --detach --network none --read-only --cap-drop ALL \
	--volume "$run:/run/plate-solver" --volume "$frames:/frames:ro" "$image" --frames /frames)
trap 'docker rm --force "$id" >/dev/null; rm -rf "$run" "$frames"' EXIT

for _ in $(seq 50); do
	if docker exec "$id" /plate-solver ready 2>/dev/null; then
		break
	fi
	sleep 0.1
done
docker exec "$id" /plate-solver ready

answer=$(curl --fail --silent --show-error --unix-socket "$run/plate-solver.sock" \
	http://plate-solver/stars --data '{"frame": "dark.fits"}')
echo "$answer"
grep -q '"found":0' <<<"$answer"

docker stop "$id" >/dev/null
status=$(docker inspect --format '{{.State.ExitCode}}' "$id")
if [ "$status" -ne 0 ]; then
	echo "$image: the server exited with $status after SIGTERM, want 0" >&2
	exit 1
fi
