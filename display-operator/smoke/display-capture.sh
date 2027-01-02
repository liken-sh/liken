#!/usr/bin/env bash
# Checks the display-capture image before CI publishes it. The capture
# server runs /usr/bin/ffmpeg by that absolute path, so the check
# fails when ffmpeg is not there or does not start. It also encodes a
# short clip from raw frames with the options that the server gives
# ffmpeg for its input, because a new ffmpeg can refuse one of them. CI has
# no GPU, so the clip uses an encoder that runs on the CPU. Last, it starts
# the server and reads its probes and its metrics.
#
# Usage: display-capture.sh <image>
#
#   <image>  the full reference of the display-capture image in the
#            local Docker daemon, for example
#            ghcr.io/liken-sh/display-capture:2026.10.02-001
set -euo pipefail

image=$1

"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html usr/share/doc/weston-output-capture/copyright

work=$(mktemp -d)
server=
trap 'if [ -n "$server" ]; then docker rm -f "$server" > /dev/null; fi; rm -rf "$work"' EXIT

docker run --rm --entrypoint /usr/bin/ffmpeg \
  "$image" -version > "$work/capture-ffmpeg.txt"
grep -q '^ffmpeg version ' "$work/capture-ffmpeg.txt"

# The tests of capture/src/encoding.rs compare these options with the
# server's.
head -c $((64 * 64 * 4 * 15)) /dev/zero |
  docker run --rm -i --entrypoint /usr/bin/ffmpeg "$image" \
    -hide_banner -nostdin -f rawvideo -pixel_format bgra -video_size 64x64 -framerate 15 -use_wallclock_as_timestamps 1 -i pipe:0 \
    -c:v mpeg4 -g 15 -bf 0 -flush_packets 1 -f mp4 \
    -movflags frag_keyframe+empty_moov+default_base_moof \
    -frag_duration 1000000 pipe:1 > "$work/clip.mp4"
test -s "$work/clip.mp4"

# The server has no certificate here, so it is alive and not ready.
server=$(docker run -d -p 127.0.0.1::9200 "$image")
address=$(docker port "$server" 9200/tcp)
curl -fsS --retry 10 --retry-connrefused --retry-all-errors --retry-delay 1 \
  "http://$address/healthz" > /dev/null
test "$(curl -sS -o /dev/null -w '%{http_code}' "http://$address/readyz")" = 503
curl -fsS "http://$address/metrics" > "$work/metrics.txt"
grep -q '^display_capture_conversion{graph="software"} 1$' "$work/metrics.txt"
grep -q '^liken_build_info{component="display-capture",' "$work/metrics.txt"
