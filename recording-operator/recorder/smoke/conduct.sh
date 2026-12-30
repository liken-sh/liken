#!/usr/bin/env bash
# Sends a MIDI clock at the speed of a real PipeWire, and compares the time of
# each tick with its frame on the clock of the Sink.
#
# Usage: conduct.sh <recorder image> <smoke image> <audio-operator image>
#
#   <recorder image>        built from the target recording-operator-recorder
#   <smoke image>           built from the target smoke, which has the mixer
#   <audio-operator image>  the PipeWire and WirePlumber daemons, and pw-cli
#
# Run this by hand after a change to src/conductor/ or to ../playback. It needs
# docker and python3. CPUS is the list of the processors for all containers, and
# LOAD the number of programs that keep them busy. The chord loop plays at each of
# TEMPOS for SECONDS_EACH, first without and then with it.
#
# Nothing here can reach a sound card or a MIDI device. Docker gives the
# containers no devices. A FIFO is the cable, and the Sink of smoke/mixer.rs has
# a timer of the machine as its clock. The conductor has the limit that a claim
# gives it when its DeviceClass allows realtime priority.
set -euo pipefail
export LC_ALL=C

recorder=$1
smoke=$2
daemons=$3
here=$(cd "$(dirname "$0")" && pwd)
cpus=${CPUS:-0-3}

run="conductor-smoke-$$"
runtime=/var/run/audio.liken.sh
work=$(mktemp -d)
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-mixer" "$run-twin" "$run-conductor" "$run-load" \
    > /dev/null 2>&1 || true
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "$1" >&2
  for name in pipewire wireplumber mixer conductor; do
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
    --cap-drop ALL --security-opt no-new-privileges --cpuset-cpus "$cpus" \
    -e PIPEWIRE_RUNTIME_DIR="$runtime" -e XDG_RUNTIME_DIR="$runtime" \
    -e PIPEWIRE_REMOTE="$runtime/pipewire-0" "$@" > /dev/null
}

start_mixer() {
  start "${1:-mixer}" --user "$(id -u):$(id -g)" --entrypoint /mixer "$smoke" smoke-mixer smoke-inputs
}

docker volume create "$run" > /dev/null
chmod 755 "$work"
mkfifo "$work/clock"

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
clock_node() {
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" /usr/bin/pw-cli create-node adapter "{
    factory.name = support.null-audio-sink, node.name = smoke-$1-clock, node.group = $1-clock,
    media.class = Audio/Sink, audio.channels = 1, audio.position = [ AUX0 ],
    object.linger = true, node.driver = true, priority.driver = 1000, clock.name = $1-clock,
    node.always-process = true }" > /dev/null
}
new_clock() {
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" /usr/bin/pw-cli destroy smoke-sink-clock > /dev/null
  clock_node sink
}
stalled() {
  docker pause "$run-pipewire" > /dev/null
  sleep 0.2
  docker unpause "$run-pipewire" > /dev/null
}
clock_node sink
clock_node source
start_mixer
if [ "${LOAD:-0}" -gt 0 ]; then
  # shellcheck disable=SC2016 # the shell in the container expands it
  start load --user "$(id -u):$(id -g)" -e LOAD="$LOAD" --entrypoint /bin/sh "${LOAD_IMAGE:-ubuntu:26.04}" \
    -c 'for _ in $(seq "$LOAD"); do while :; do :; done & done; wait'
fi

for cycle in ${CYCLES:-64 256 1024 2048}; do
  echo "=== cycles of $cycle frames"
  rm -f "$work/clock.sock"
  start conductor --user "$(id -u):$(id -g)" --read-only --ulimit rtprio=83 \
    -e PIPEWIRE_NODE=smoke-mixer -e MIDI_DEVICE_CLOCK=/work/clock \
    -e PIPEWIRE_QUANTUM="$cycle/48000" \
    "$recorder" conduct --socket /work/clock.sock
  python3 "$here/conduct.py" "$work" steady "${BARS:-20}" || fail "the ticks are wrong"
  docker logs "$run-conductor" 2>&1 | grep "ticks went out"
  # The pod ends in the middle of a bar.
  python3 "$here/conduct.py" "$work" ending docker stop --time 10 "$run-conductor" \
    || fail "the end has no Stop"
  [ "$(docker inspect -f '{{.State.ExitCode}}' "$run-conductor")" = 0 ] || fail "the exit status is wrong"
  docker rm "$run-conductor" > /dev/null
done

echo "=== a chord loop"
rm -f "$work/clock.sock"
start conductor --user "$(id -u):$(id -g)" --read-only --ulimit rtprio=83 \
  -e PIPEWIRE_NODE=smoke-mixer -e MIDI_DEVICE_CLOCK=/work/clock \
  "$recorder" conduct --socket /work/clock.sock
for tempo in ${TEMPOS:-40 120 480}; do
  python3 "$here/conduct.py" "$work" chords "$tempo" "${SECONDS_EACH:-30}" || fail "the ticks are wrong"
done
echo "The same runs in the log of the conductor:"
docker logs "$run-conductor" 2>&1 | grep "ticks went out"
docker rm -f "$run-conductor" > /dev/null

echo "=== breaks and faults"
rm -f "$work/clock.sock"
start conductor --user "$(id -u):$(id -g)" --read-only --ulimit rtprio=83 \
  -e PIPEWIRE_NODE=smoke-mixer -e MIDI_DEVICE_CLOCK=/work/clock \
  "$recorder" conduct --socket /work/clock.sock
echo "--- the clock of the Sink is another one"
export -f clock_node new_clock stalled
export run runtime
python3 "$here/conduct.py" "$work" broken bash -c new_clock || fail "the break stopped the band"
echo "--- PipeWire stands still for 0.2 seconds"
python3 "$here/conduct.py" "$work" broken bash -c stalled || fail "the break stopped the band"
echo "--- the Sink goes, and one with its name is there"
start_mixer twin
sleep 1
python3 "$here/conduct.py" "$work" broken docker rm -f "$run-mixer" || fail "the break stopped the band"
echo "--- the Sink is gone for good"
python3 "$here/conduct.py" "$work" gone docker rm -f "$run-twin" || fail "the end has no Stop"
start_mixer
sleep 1
python3 "$here/conduct.py" "$work" steady 4 || fail "the clock didn't start again"
