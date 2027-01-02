#!/usr/bin/env bash
# Plays clicks and layers through a real PipeWire while the recorder records
# them, and checks that each one is in the files where the anchors of the
# player say, and that the recording has no gap.
#
# Usage: play.sh <recorder image> <smoke image> <audio-operator image>
#
#   <recorder image>        built from the target recording-operator-recorder
#   <smoke image>           built from the target smoke, which has the mixer and pw-cat
#   <audio-operator image>  the PipeWire and WirePlumber daemons, and pw-cli
#
# Run this by hand after a change to src/player/, to ../playback, or to the
# image. No test in `cargo test` covers the PipeWire client. It needs docker,
# curl, jq, and python3, and 1 GB in $TMPDIR.
#
# Nothing here can reach a sound card. Docker gives the containers no
# devices, and the containers share a PipeWire socket in a volume of their
# own, so they can't reach the machine's own PipeWire either.
#
# smoke/mixer.rs is the mixer: a Sink and a Source with 18 channels and a clock
# each, and a cable of exactly 50 ms from the one to the other. Both clocks are
# timers of one machine, so this can't show the latency of a card.
set -euo pipefail
export LC_ALL=C

recorder=$1
smoke=$2
daemons=$3
here=$(cd "$(dirname "$0")" && pwd)

run="player-smoke-$$"
runtime=/var/run/audio.liken.sh
work=$(mktemp -d)
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-mixer" "$run-player" "$run-recorder" \
    "$run-measure" "$run-song" > /dev/null 2>&1 || true
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "$1" >&2
  for name in pipewire wireplumber mixer player recorder; do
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
    --cap-drop ALL --security-opt no-new-privileges \
    -e PIPEWIRE_RUNTIME_DIR="$runtime" -e XDG_RUNTIME_DIR="$runtime" \
    -e PIPEWIRE_REMOTE="$runtime/pipewire-0" "$@" > /dev/null
}

in_pipewire() {
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" "$@"
}

# client NAME NODE ARGS... runs the program with the claim for one side of the
# mixer, as the operator's pods do.
client() {
  name=$1
  node=$2
  shift 2
  start "$name" --user "$(id -u):$(id -g)" --read-only -p 127.0.0.1::8080 \
    -e PIPEWIRE_NODE="$node" "$recorder" "$@"
}

# wait_for ADDRESS FILTER FILE follows GET /state until a line matches.
wait_for() {
  curl -s --retry 10 --retry-all-errors --max-time 60 -o /dev/null "http://$1/" \
    || fail "nothing listened at $1"
  # curl fails when jq has its answer and stops reading.
  { curl -sN --max-time 60 "http://$1/state" || true; } \
    | jq -cn --unbuffered "first(inputs | select($2))" > "$work/$3" || true
  [ -s "$work/$3" ] || fail "no state matched $2"
}

put() {
  curl -sS --fail-with-body --max-time 10 -X PUT --data "$2" "http://$player/$1" \
    || fail "the player refused $1"
}

start_player() {
  client player smoke-mixer play --source-node smoke-inputs --return 15,16 \
    --outbox /work/outbox --archive /work/archive
  player=$(docker port "$run-player" 8080/tcp)
}

# take NUMBER SONG BPM SECONDS plays a take, and keeps what control would
# have: the last state of the player, and the next one of the recorder.
take() {
  put load "$(cat "$work/$2.json")"
  put mix "$(jq -c --argjson bpm "$3" '{
    layers: (.layers | map({key: .id, value: 1}) | from_entries),
    click: {beatsPerMinute: $bpm, beats: 4, unit: 4, muted: (.layers | length > 0)}
  }' "$work/$2.json")"
  wait_for "$player" '.state == "ready" or .state == "stopped"' state
  rate=$(jq .sampleRate "$work/$2.json")
  put play "{\"do\":\"take\",\"run\":\"r$1\",\"from\":$((-2 * rate)),\"at\":0,\"beatOne\":0}"
  sleep "$4"
  put play "{\"do\":\"stop\",\"run\":\"r$1\"}"
  wait_for "$player" '.state == "stopped"' state
  wait_for "$recording" '.clock != null' clock
  jq -c --arg song "$2" --argjson bpm "$3" --slurpfile clock "$work/clock" \
    '{song: $song, bpm: $bpm, state: ., clock: $clock[0].clock}' "$work/state" >> "$work/takes"
}

docker volume create "$run" > /dev/null
chmod 755 "$work"
python3 "$here/play.py" write "$work"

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
# clock NAME PRIORITY creates a timer that drives the nodes in its group.
clock() {
  in_pipewire /usr/bin/pw-cli create-node adapter "{
    factory.name = support.null-audio-sink, node.name = smoke-$1, node.group = $1,
    media.class = Audio/Sink, audio.channels = 1, audio.position = [ AUX0 ],
    object.linger = true, node.driver = true, priority.driver = $2, clock.name = $1,
    node.always-process = true }" > /dev/null
}
clock sink-clock 1000
# The two clocks don't count from the same moment.
sleep 1
clock source-clock 900
start mixer --user "$(id -u):$(id -g)" --entrypoint /mixer "$smoke" smoke-mixer smoke-inputs

client recorder smoke-inputs record --session /work/session.json --outbox /work/outbox --report /work/report
recording=$(docker port "$run-recorder" 8080/tcp)
wait_for "$recording" '.capturing and .frames >= 48000 * 2' clock

echo "=== the click, with another player each time"
for number in 1 2 3 4 5 6; do
  start_player
  take "$number" click-48000 97 7
  # Half of them end as after a crash.
  if [ $((number % 2)) = 0 ]; then docker kill "$run-player" > /dev/null; fi
  docker stop --time 10 "$run-player" > /dev/null
  docker rm "$run-player" > /dev/null
done

echo "=== the click at other rates, and layers at two rates"
start_player
take 7 click-44100 120 7
take 8 click-96000 120 7
take 9 layers 120 9
docker rm -f "$run-player" > /dev/null

echo "=== a song with 8 stereo layers for a minute"
start_player
group=$(cut -d : -f 3 "/proc/$(docker inspect -f '{{.State.Pid}}' "$run-player")/cgroup")
usage() { awk '$1 == "usage_usec" { print $2 }' "/sys/fs/cgroup$group/cpu.stat"; }
put load "$(cat "$work/heavy.json")"
put mix '{"layers":{"l1":0.1,"l2":0.1,"l3":0.1,"l4":0.1,"l5":0.1,"l6":0.1,"l7":0.1,"l8":0.1},"click":{"beatsPerMinute":120,"beats":4,"unit":4,"muted":false}}'
wait_for "$player" '.state == "ready"' state
put play '{"do":"listen","run":"heavy","from":0,"beatOne":0}'
before=$(usage)
sleep 15
# The Job archives the session while it plays.
cp -R "$work/outbox/heavy" "$work/archive/room/heavy"
rm -r "$work/outbox/heavy"
sleep 15
put play '{"do":"jump","run":"heavy","from":6720000,"beatOne":0}'
sleep 15
curl -sS --fail-with-body --max-time 60 "http://$player/waves?layer=l1&from=0&step=48000&count=190" > "$work/waves"
sleep 15
echo "CPU: $((($(usage) - before) / 60000)) millicores"
awk '$1 == "anon" { printf "memory without the page cache: %d MiB\n", $2 / 1048576 }' "/sys/fs/cgroup$group/memory.stat"
awk '{ printf "the most memory with it: %d MiB\n", $1 / 1048576 }' "/sys/fs/cgroup$group/memory.peak"
wait_for "$player" '.run == "heavy"' state
jq -c '{state, at, dropouts, missing, anchors}' "$work/state"
jq -e '.state == "listening" and .dropouts == null and .missing == null and (.anchors | length) == 2' \
  "$work/state" > /dev/null || fail "the song didn't play to here as it should"
# The noise in the files is at -6 dBFS.
[ "$(jq -s '[.[].peaks[] | select(. == -6)] | length' "$work/waves")" = 190 ] \
  || fail "the wave is wrong"
curl -sS --fail-with-body --max-time 10 -X DELETE "http://$player/load"
wait_for "$player" '.state == "idle"' state
docker rm -f "$run-player" > /dev/null

echo "=== the round trip, while another program plays on the same Sink"
python3 -c '
import array, math, sys
# One second of a quiet tone on 17 and 18.
tones = (0.001 * math.sin(math.tau * 220 * i / 48000) for i in range(48000))
frames = array.array("f", (v for tone in tones for v in [0.0] * 16 + [tone, tone]))
with open(sys.argv[1], "wb") as song:
    for _ in range(60):
        song.write(frames.tobytes())
' "$work/song"
channels=$(seq -s , -f 'AUX%g' 0 17)
start song --user "$(id -u):$(id -g)" --entrypoint /usr/bin/pw-cat "$smoke" \
  --playback --raw --format f32 --rate 48000 --channels 18 --channel-map "$channels" \
  -P '{ stream.dont-remix = true }' --target smoke-mixer /work/song
sleep 1
start measure --user "$(id -u):$(id -g)" --read-only -e PIPEWIRE_NODE=smoke-mixer "$recorder" \
  measure --source-node smoke-inputs --return 15,16 --in 15 --report /work/measured
[ "$(docker wait "$run-measure")" = 0 ] || { docker logs "$run-measure"; fail "the measurement failed"; }
cat "$work/measured"
echo
[ "$(docker inspect -f '{{.State.Running}}' "$run-song")" = true ] || fail "the other program stopped"
docker rm -f "$run-song" > /dev/null

docker stop --time 60 "$run-recorder" > /dev/null
echo "=== the files"
cat "$work/outbox/smoke/gaps.jsonl"
python3 "$here/play.py" check "$work" || fail "the clicks are in the wrong place"
[ "$(wc -l < "$work/outbox/smoke/gaps.jsonl")" = 1 ] || fail "the recording has gaps"
echo "the recording has no gap"
