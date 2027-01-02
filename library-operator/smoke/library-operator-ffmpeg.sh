#!/usr/bin/env bash
# Proves the library-operator-ffmpeg image before it ships.
#
# Usage: library-operator-ffmpeg.sh <image>
#
#   <image>  the full reference of the ffmpeg image, for example
#            ghcr.io/liken-sh/library-operator-ffmpeg:2026.10.02-001.
#            The image must be in the local Docker daemon.
#
# The runner has no GPU, so nothing here decodes on hardware. What can
# break invisibly is the dynamic closure, so each binary of ffmpeg proves
# that it loads its libraries by answering one flag, and the trickplay
# worker makes the tiles of a short video.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html \
  usr/share/doc/mozilla-ca/copyright

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

docker run --rm --entrypoint /usr/bin/ffprobe "$image" -version
docker run --rm --entrypoint /usr/bin/ffmpeg "$image" -version
# The runner has no GPU to decode on, so the check is that this ffmpeg
# was built with the VA-API decoder at all. grep -q closes the pipe
# early, docker dies on the closed pipe, and pipefail fails the check,
# so the output goes to a file first.
docker run --rm --entrypoint /usr/bin/ffmpeg "$image" -hwaccels > "$work/hwaccels.txt"
grep -q vaapi "$work/hwaccels.txt"

# The trickplay worker, on a short test video that the image's own ffmpeg
# makes. It reads its one video from the bus, decodes it in software, and
# writes the tiles and the ledger.
title="Test Pattern (2026)"
video="$title/$title.mkv"
mkdir -p "$work/$title"
# The containers run as this user, so the files they write in the work
# directory are this user's to delete.
run() {
  docker run --rm --user "$(id -u):$(id -g)" --volume "$work:/library" "$@"
}
run --entrypoint /usr/bin/ffmpeg "$image" -hide_banner -loglevel error \
  -f lavfi -i testsrc2=duration=30:size=640x360:rate=24 -c:v mpeg4 -g 24 "/library/$video"
size=$(stat -c %s "$work/$video")

# The stand-in broker, which has the one retained message of the list.
list=smoke-walk-1
topic="liken/library/libraries/smoke/movies/missing/trickplay/$list/0"
# Read the port from this broker. Another run may already be listening
# on the same host, so a successful connection alone cannot prove readiness.
exec {ready}< <(exec python3 "$(dirname "$0")/broker.py" "$topic" "$video" "$size" 30000 "$work/published")
broker=$!
cleanup() {
  kill "$broker" 2>/dev/null || true
  wait "$broker" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
if ! read -r -t 5 port <&"$ready"; then
  echo "$image: the broker did not report a listening port" >&2
  exit 1
fi
exec {ready}<&-

# The program of the phases that open a media file reads its work from its
# environment. Without a catalog it says what it needs and ends.
if run --env LIBRARY_KIND=movies --env LIBRARY_FACTS=probe "$image" facts > "$work/facts.txt" 2>&1; then
  echo "$image: the facts ran with no catalog" >&2
  exit 1
fi
grep -q LIBRARY_CATALOG_DATABASE "$work/facts.txt"

run --network host \
  --env LIBRARY_FACT=trickplay --env LIBRARY_KIND=movies --env LIBRARY_ROOT= \
  --env LIBRARY_NAMESPACE=smoke --env LIBRARY_NAME=movies \
  --env LIBRARY_BUS_ADDRESS="mqtt://127.0.0.1:$port" --env LIBRARY_WORK_LIST="$list" \
  --env JOB_COMPLETION_INDEX=0 --env JOB_NAME=smoke --entrypoint /trickplay "$image"
grep -q 'result: found' "$work/$title/.liken/trickplay.yaml"
test -n "$(find "$work/$title/$title.trickplay" -name 0.jpg -size +0)"
