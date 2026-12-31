#!/usr/bin/env bash
# Saves notes with a recorder that has no tracks, beside a session of a real
# PipeWire, and compares the place of each note in its MIDI file with the time at
# which it was played.
#
# Usage: notes.sh <recorder image> <smoke image> <audio-operator image>
#
#   <recorder image>        built from the target recording-operator-recorder
#   <smoke image>           built from the target smoke, which has the mixer
#   <audio-operator image>  the PipeWire and WirePlumber daemons, and pw-cli
#
# Run this by hand after a change to ../hearing/src/capture.rs. It needs docker, curl, jq, and
# python3.
#
# Nothing here can reach a sound card or a MIDI device. Docker gives the containers no
# devices. A FIFO is the cable, and smoke/mixer.rs is the mixer, whose two sides have a
# timer of the machine as their clock.
set -euo pipefail
export LC_ALL=C

recorder=$1
smoke=$2
daemons=$3
here=$(cd "$(dirname "$0")" && pwd)

run="notes-smoke-$$"
runtime=/var/run/audio.liken.sh
work=$(mktemp -d)
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-mixer" "$run-session" "$run-notes" \
    > /dev/null 2>&1 || true
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "$1" >&2
  for name in pipewire wireplumber mixer session notes; do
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

# record NAME NODE runs a recorder with the claim for one side of the mixer.
record() {
  start "$1" --user "$(id -u):$(id -g)" --read-only -p 127.0.0.1::8080 \
    -e PIPEWIRE_NODE="$2" -e MIDI_DEVICE_DRUMS=/work/drums "$recorder" \
    record --session "/work/$1.json" --outbox /work/outbox --report "/work/report-$1"
}

# wait_for NAME FILTER follows GET /state until a line matches.
wait_for() {
  address=$(docker port "$run-$1" 8080/tcp)
  curl -s --retry 10 --retry-all-errors --max-time 60 -o /dev/null "http://$address/" \
    || fail "nothing listened at $address"
  # curl fails when jq has its answer and stops reading.
  { curl -sN --max-time 60 "http://$address/state" || true; } \
    | jq -cn --unbuffered "first(inputs | select($2))" > "$work/state" || true
  [ -s "$work/state" ] || fail "no state of $1 matched $2"
}

archive() {
  docker run --rm --user "$(id -u):$(id -g)" --cap-drop ALL --read-only --network none \
    -v "$work:/work" "$recorder" archive --session "/work/$1.json" \
    --outbox /work/outbox --archive /work/archive --report /work/report > /dev/null \
    || fail "the archive failed: $(cat "$work/report")"
}

docker volume create "$run" > /dev/null
chmod 755 "$work"
mkdir "$work/outbox" "$work/archive"
mkfifo "$work/drums"
# While this is open, the recorder doesn't see the end of the FIFO.
exec 3<> "$work/drums"
jq -n '{uid: "smoke", name: "smoke", studio: "room", directory: "room/smoke", logClock: true,
  tracks: [{name: "in-1", channel: 1}],
  wiring: {source: "smoke-inputs", channels: [{number: 1, name: "in-1"}]}, groups: [], markers: []}' \
  > "$work/session.json"
jq '{uid: "smoke-pods", name, studio, directory: "room/smoke/pods", alignTo: .uid, tracks: [],
  wiring: {source: "smoke-inputs", channels: []}, groups: [], markers: [],
  instruments: [{name: "drums", returns: [], ports: [{name: "notes", role: "playedFrom", device: "MIDI_DEVICE_DRUMS"}]}]}' \
  "$work/session.json" > "$work/notes.json"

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
for side in sink source; do
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" /usr/bin/pw-cli create-node adapter "{
    factory.name = support.null-audio-sink, node.name = smoke-$side-clock, node.group = $side-clock,
    media.class = Audio/Sink, audio.channels = 1, audio.position = [ AUX0 ],
    object.linger = true, node.driver = true, priority.driver = 1000, clock.name = $side-clock,
    node.always-process = true }" > /dev/null
done
start mixer --user "$(id -u):$(id -g)" --entrypoint /mixer "$smoke" smoke-mixer smoke-inputs

record session smoke-inputs
wait_for session '.capturing and .frames >= 48000 * 3'
record notes smoke-mixer
wait_for notes '.capturing and .notes.drums.capturing and .frames >= 48000 * 4'
python3 "$here/notes.py" play "$work" 20
echo "=== the recorder of the notes is killed, and another one goes on"
docker kill "$run-notes" > /dev/null
docker rm "$run-notes" > /dev/null
record notes smoke-mixer
wait_for notes '.capturing and .notes.drums.capturing and .gaps == 2'
python3 "$here/notes.py" play "$work" 20
wait_for session '.clock != null'
cp "$work/state" "$work/clock"
sleep 2
for name in notes session; do
  docker stop --time 60 "$run-$name" > /dev/null
  [ "$(docker inspect -f '{{.State.ExitCode}}' "$run-$name")" = 0 ] || fail "the exit status of $name is wrong"
done
jq -e '.gaps == 0' "$work/state" > /dev/null || fail "the session has a gap"

archive session
archive notes
[ -z "$(ls "$work/outbox")" ] || fail "the outbox still has files"
cat "$work/archive/room/smoke/pods/session.yaml"
python3 "$here/notes.py" check "$work" || fail "the notes are in the wrong place"
