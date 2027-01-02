#!/usr/bin/env bash
# Checks the image of the outbox and solver pods: its notices, the list of an
# outbox, the delete of a centering frame by the user of the pods, the answer
# without a plate-solver, and a clean stop.
#
# Usage: frames.sh <image>
set -euo pipefail

image=$1
root=$(cd "$(dirname "$0")/../.." && pwd)

bash "$root/notices/check.sh" "$image" \
	usr/share/doc/rust/COPYRIGHT-library.html

# The directory stands in for the outbox claim.
outbox=$(mktemp -d)
containers=()
trap '[ ${#containers[@]} = 0 ] || docker rm --force "${containers[@]}" >/dev/null; rm -rf "$outbox"' EXIT
mkdir -p "$outbox/east-main/east-tonight/m42" "$outbox/east-main/east-tonight/_centering"
touch "$outbox/east-main/east-tonight/m42/M42_0001.fits" "$outbox/east-main/east-tonight/_centering/0f3a.fits"
chmod -R a+rwX "$outbox"

# Runs the program with a free port of this machine, and sets id and url.
start() {
	id=$(docker run --detach --read-only --cap-drop ALL --publish 127.0.0.1::8080 \
		--volume "$outbox:/outbox" "$image" "$@" --plate-solver /run/plate-solver.sock)
	containers+=("$id")
	url=http://$(docker port "$id" 8080/tcp)
	for _ in $(seq 50); do
		curl --silent --output /dev/null "$url" && return
		sleep 0.1
	done
	echo "$image $1 doesn't answer:" >&2
	docker logs "$id" >&2
	exit 1
}

# Checks that the program ends with 0 on SIGTERM.
stop() {
	docker stop "$id" >/dev/null
	status=$(docker inspect --format '{{.State.ExitCode}}' "$id")
	[ "$status" = 0 ] || { echo "$image exited with $status after SIGTERM, want 0" >&2; exit 1; }
}

start outbox
answer=$(curl --fail --silent --show-error "$url/outbox")
echo "$answer"
grep -q '"frames":\["east-main/east-tonight/m42/M42_0001.fits"\]' <<<"$answer"
curl --fail --silent --show-error --request DELETE "$url/centering/0f3a"
[ ! -e "$outbox/east-main/east-tonight/_centering/0f3a.fits" ]
[ -e "$outbox/east-main/east-tonight/m42/M42_0001.fits" ]
stop

start solver
status=$(curl --silent --output /dev/null --write-out '%{http_code}' "$url/catalog")
[ "$status" = 503 ] || { echo "$image answered $status without a plate-solver, want 503" >&2; exit 1; }
stop
