#!/usr/bin/env bash
# Plays a song through the splitter in a real PipeWire, and compares what
# comes back with it. Then it kills the splitter again and again while the
# recorder records the same Source, and checks that the recording has no gap.
#
# Usage: run.sh <splitter image> <recorder image> <smoke image> <audio-operator image>
#
#   <splitter image>        built from the target recording-operator-splitter
#   <recorder image>        built from the target recording-operator-recorder
#   <smoke image>           built from the target smoke of ../../recorder/Dockerfile,
#                           which has pw-cat. ../../recorder/README.md says how
#   <audio-operator image>  the PipeWire and WirePlumber daemons, and pw-cli
#
# Run this by hand after a change to src/client.rs, ../playback, src/engine.rs,
# or the image. No test in `cargo test` covers them. It needs docker, curl, jq, and
# python3, and 1 GB in $TMPDIR. shares.py writes the model, whose parts are
# known shares of the song.
#
# Nothing here can reach a sound card. Docker gives the containers no
# devices, and the containers share a PipeWire socket in a volume of their
# own, so they can't reach the machine's own PipeWire either.
#
# The Source and the Sink have a clock each, as the two sides of a mixer have
# in PipeWire. Both clocks are timers of one machine, so this can't show a
# drift between them, or the latency of a card.
set -euo pipefail
export LC_ALL=C

splitter=$1
recorder=$2
smoke=$3
daemons=$4
here=$(cd "$(dirname "$0")" && pwd)

# Fails when the image lacks the license notices of the third-party
# software in it.
"$here/../../../notices/check.sh" "$splitter" \
  usr/share/doc/rust/COPYRIGHT-library.html usr/share/doc/openvino/EULA.txt

run="splitter-smoke-$$"
runtime=/var/run/audio.liken.sh
work=$(mktemp -d)
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-source" "$run-sink" \
    "$run-node" "$run-splitter" "$run-recorder" > /dev/null 2>&1 || true
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "$1" >&2
  for name in pipewire wireplumber source splitter recorder; do
    echo "--- the log of $name" >&2
    docker logs --tail 40 "$run-$name" >&2 2>&1 || true
  done
  exit 1
}

# start NAME [ARGS...] runs a container beside the daemon.
start() {
  name=$1
  shift
  docker run -d --name "$run-$name" -v "$run:$runtime" -v "$work:/work" \
    --cap-drop ALL --security-opt no-new-privileges --ulimit rtprio=95 \
    -e PIPEWIRE_RUNTIME_DIR="$runtime" -e XDG_RUNTIME_DIR="$runtime" \
    -e PIPEWIRE_REMOTE="$runtime/pipewire-0" "$@" > /dev/null
}

in_pipewire() {
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" "$@"
}

positions=$(seq -s , 0 17 | sed 's/[0-9]\+/AUX&/g')

# clock NODE GROUP PRIORITY creates a Sink with 18 channels that is a clock
# too, for itself and for the nodes in its group.
clock() {
  in_pipewire /usr/bin/pw-cli create-node adapter "{
    factory.name = support.null-audio-sink, node.name = $1, node.group = $2,
    media.class = Audio/Sink, audio.channels = 18, audio.position = [ $positions ],
    object.linger = true, node.driver = true, priority.driver = $3, clock.name = $1,
    node.always-process = true }" > /dev/null
}

# cat_pipewire NAME CHANNELS PROPERTIES ARGS... runs pw-cat.
cat_pipewire() {
  name=$1
  channels=$2
  properties=$3
  shift 3
  start "$name" --user "$(id -u):$(id -g)" --entrypoint /usr/bin/pw-cat "$smoke" \
    --raw --format f32 --rate 48000 --channels "$channels" \
    --channel-map "$(cut -d , -f "1-$channels" <<< "$positions")" -P "$properties" "$@"
}

# The mixer's Source plays the song once. Its node goes away at the end.
start_source() {
  cat_pipewire source 18 "{ media.class = Audio/Source, node.name = smoke-source
    node.group = source-clock, node.always-process = true }" \
    --playback --target 0 /work/song
}

start_splitter() {
  start splitter --user 1000:1000 --read-only -v "$work/model:/model:ro" \
    -p 127.0.0.1::8080 -e PIPEWIRE_NODE=smoke-sink "$splitter" run \
    --source-node smoke-source --in 17,18 --return 15,16 --threads 2
  address=$(docker port "$run-splitter" 8080/tcp)
}

# wait_for ADDRESS FILTER follows GET /state until a line matches.
wait_for() {
  curl -s --retry 10 --retry-all-errors --max-time 60 -o /dev/null "http://$1/" \
    || fail "nothing listened at $1"
  # curl fails when jq has its answer and stops reading.
  { curl -sN --max-time 90 "http://$1/state" || true; } \
    | jq -n --unbuffered "first(inputs | select($2))" > "$work/state" || true
  [ -s "$work/state" ] || fail "no state matched $2"
}

put_without() {
  curl -sS --fail-with-body --max-time 10 -X PUT --data "$1" "http://$address/without" \
    || fail "the splitter refused $1"
}

docker volume create "$run" > /dev/null
mkdir "$work/model"
chmod 755 "$work" "$work/model"
python3 "$here/shares.py" "$work/model"
python3 "$here/song.py" write "$work/song"

start pipewire --cap-add SYS_NICE --entrypoint /usr/bin/pipewire "$daemons"
# The daemon creates its socket before it can answer, and nothing tells a
# client when it will.
for attempt in $(seq 10); do
  timeout 5 docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" \
    /usr/bin/pw-cli info 0 > /dev/null 2>&1 && break
  [ "$attempt" -lt 10 ] || fail "PipeWire never answered"
  sleep 1
done
start wireplumber --cap-add SYS_NICE --entrypoint /usr/bin/wireplumber "$daemons" \
  --profile=main-embedded
clock smoke-sink sink-clock 1000
clock smoke-source-clock source-clock 900

echo "=== the song"
start_splitter
wait_for "$address" '.state != "loading"'
put_without '[]'
cat_pipewire sink 18 "{ stream.capture.sink = true, stream.dont-remix = true, node.dont-reconnect = true }" \
  --record --target smoke-sink /work/sink
cat_pipewire node 6 "{ stream.dont-remix = true, node.dont-reconnect = true }" --record --target liken.play-along /work/node
start_source
wait_for "$address" '.state == "playing"'
jq -c '{state, delay}' "$work/state"
sleep 20
put_without '["drums"]'
wait_for "$address" '.state == "silent" or .state == "failed"'
docker logs "$run-splitter" 2>&1 | sed 's/^/  /'
docker rm -f "$run-sink" "$run-node" "$run-source" "$run-splitter" > /dev/null
python3 "$here/song.py" check "$work/song" "$work/sink" "$work/node" \
  || fail "the song came back wrong"

echo "=== the recorder while the splitter starts and dies"
# Two minutes of silence after the song, so that the Source stays there.
truncate -s "+$((120 * 48000 * 18 * 4))" "$work/song"
start_source
mkdir "$work/outbox"
jq -n '{
  uid: "smoke", name: "smoke", studio: "smoke", directory: "smoke",
  tracks: [range(1; 19) | {name: "track-\(.)", channel: .}],
  wiring: {source: "smoke-source", channels: []}, groups: [], markers: []
}' > "$work/session.json"
start recorder --user "$(id -u):$(id -g)" -p 127.0.0.1::8080 \
  -e PIPEWIRE_NODE=smoke-source "$recorder" record --session /work/session.json \
  --outbox /work/outbox --report /work/report
recording=$(docker port "$run-recorder" 8080/tcp)
wait_for "$recording" '.capturing and .frames >= 48000 * 2'
for _ in 1 2 3 4; do
  start_splitter
  wait_for "$address" '.state == "starting" or .state == "playing" or .state == "silent"'
  sleep 3
  docker kill "$run-splitter" > /dev/null
  docker rm "$run-splitter" > /dev/null
  sleep 1
done
wait_for "$recording" 'true'
jq -c '{capturing, frames, gaps}' "$work/state"
docker stop --time 60 "$run-recorder" > /dev/null
cat "$work/outbox/smoke/gaps.jsonl"
[ "$(wc -l < "$work/outbox/smoke/gaps.jsonl")" = 1 ] || fail "the recording has gaps"
echo "the recording has no gap"
