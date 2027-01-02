#!/usr/bin/env bash
# Proves the library-operator-titles image before it ships.
#
# Usage: library-operator-titles.sh <image>
#
#   <image>  the full reference of the titles image, for example
#            ghcr.io/liken-sh/library-operator-titles:2026.11.14-001.
#            The image must be in the local Docker daemon.
#
# The tool opens OpenVINO, its CPU plugin, and the models when a reading
# starts, not when it starts, so only a read proves them. The image's own
# ffmpeg makes a short test video in a movie folder, with the time of
# each frame drawn on it, and the worker runs on it the way a pod of the
# worker Job runs: it reads its one video from the bus, reads the text in
# it, and writes the ledger. A worker pod reads the
# retained message at its index from the broker, and this script stands
# in for the broker with a server that holds that one message, because
# the broker is upstream's, and the session the pod speaks is proved by
# the tests of the crate work and on a test cluster.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes, the notice and the licenses of the
# models, and the SBOM record of OpenVINO and the models, in which syft
# finds no package of its own.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html \
  usr/share/doc/openvino/EULA.txt \
  usr/share/titles/models/NOTICE \
  usr/share/titles/models/text_detection_en_ppocrv3_2023may.LICENSE \
  usr/share/titles/models/text_recognition_ch_ppocrv4.LICENSE \
  usr/share/doc/liken/library-operator-titles.cdx.json

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The containers run as this user, so the files they write in the work
# directory are this user's to delete.
run() {
  docker run --rm --user "$(id -u):$(id -g)" --volume "$work:/library" "$@"
}

title="Test Pattern (2026)"
video="$title/$title.mkv"
mkdir -p "$work/$title"

# Eight seconds of ffmpeg's test pattern, which draws the time of each
# frame in a font of its own, so the detector has a box to find and the
# reader a line to read. The image holds no font file, so a filter that
# draws text from one cannot run in it. The pattern is made small and
# scaled up, which makes its text as tall as a line of end titles.
run --entrypoint /usr/bin/ffmpeg "$image" -hide_banner -loglevel error \
  -f lavfi -i "testsrc2=duration=8:size=320x180:rate=24,scale=1280:720:flags=neighbor" \
  -c:v mpeg4 -q:v 3 -g 24 "/library/$video"

# The tool alone, as a person runs it from the image. The reading holds
# a header and a line for each second, and the reader read the time
# that the pattern draws.
run "$image" read "/library/$video"
reading="$work/$title/.liken/titles/$title.mkv.jsonl"
test "$(wc -l < "$reading")" -ge 8
grep -q '"00:00:0' "$reading"

# The worker. The reading goes first, so the worker runs the read itself.
rm "$reading"
size=$(stat -c %s "$work/$video")

# The stand-in broker, which has the one retained message of the list.
list=smoke-walk-1
topic="liken/library/libraries/smoke/movies/missing/titles/$list/0"
# Read the port from this broker. Another run may already be listening
# on the same host, so a successful connection alone cannot prove readiness.
exec {ready}< <(exec python3 "$(dirname "$0")/broker.py" "$topic" "$video" "$size" 8000 "$work/published")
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

run --network host \
  --env LIBRARY_FACT=titles --env LIBRARY_KIND=movies --env LIBRARY_ROOT= \
  --env LIBRARY_NAMESPACE=smoke --env LIBRARY_NAME=movies \
  --env LIBRARY_BUS_ADDRESS="mqtt://127.0.0.1:$port" --env LIBRARY_WORK_LIST="$list" \
  --env JOB_COMPLETION_INDEX=0 --env JOB_NAME=smoke "$image" worker
grep -q 'result: found' "$work/$title/.liken/titles.yaml"
test -s "$reading"

# The fit, on copies of the reading and a mark for each. The titles of each
# copy start at another second. They are a library of their own,
# so the video of the worker is not in the fit.
python3 - "$reading" "$work/fit" <<'PYTHON'
import json, sys
from pathlib import Path

lines = Path(sys.argv[1]).read_text().splitlines()
header, row = json.loads(lines[0]), json.loads(lines[1])
row.pop("lines", None)
for n in range(10):
    name = f"Film {n:02} (2026)"
    start = 30 + n * 7 % 20
    folder = Path(sys.argv[2], name, ".liken/titles")
    folder.mkdir(parents=True)
    Path(sys.argv[2], name, f"{name}.mkv").write_text("video")
    header.update(video=f"{name}.mkv", size=5, duration=60.0, ranges=[[0.0, 60.0]])
    rows = [header]
    for second in range(60):
        text = second >= start
        box = [[0.5, 0.5, 0.4, 0.05]] if text else []
        rows.append({**row, "t": float(second), "boxes": box, "coverage": 0.02 if text else 0.0, "dark": 0.9 if text else 0.2})
    (folder / f"{name}.mkv.jsonl").write_text("".join(json.dumps(r) + "\n" for r in rows))
    mark = f"marks:\n    - path: {name}.mkv\n      kind: credits\n      start: {start * 1000}\n      source: theintrodb\n"
    (folder.parent / "marks.yaml").write_text(mark)
PYTHON
run --network host \
  --env LIBRARY_KIND=movies --env LIBRARY_ROOT=fit \
  --env LIBRARY_NAMESPACE=smoke --env LIBRARY_NAME=movies \
  --env LIBRARY_BUS_ADDRESS="mqtt://127.0.0.1:$port" --env JOB_NAME=smoke "$image" fit
grep -q '^liken/library/libraries/smoke/movies/titles-fit .*"result":"fitted"' "$work/published"
test -s "$work/fit/.liken/titles/model.json"

# The Job that places the end titles runs the other program of this image,
# which reads its work from its environment. Without a catalog it says what
# it needs and ends.
if run --env LIBRARY_KIND=movies --entrypoint /library-operator-programs "$image" titles-place > "$work/place.txt" 2>&1; then
  echo "$image: the placing of the end titles ran with no catalog" >&2
  exit 1
fi
grep -q LIBRARY_CATALOG_DATABASE "$work/place.txt"
