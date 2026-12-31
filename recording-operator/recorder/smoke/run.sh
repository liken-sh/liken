#!/usr/bin/env bash
# Records a known signal through a real PipeWire, archives it, and
# compares every sample with the one that was played.
#
# Usage: run.sh <recorder image> <smoke image> <audio-operator image>
#
#   <recorder image>        built from the target recorder
#   <smoke image>           built from the target smoke, which adds the
#                           program that plays and checks the signal
#   <audio-operator image>  the PipeWire and WirePlumber daemons. The
#                           recorder's image has only the client library.
#
# Run this by hand after a change to ../hearing/src/capture.rs or to the image. No
# test in `cargo test` covers either. It needs docker, curl, and jq, and
# 500 MB in $TMPDIR.
#
# Nothing here can reach a sound card. Docker gives the containers no
# devices, and the containers share a PipeWire socket in a volume of
# their own, so they can't reach the machine's own PipeWire either.
#
# Each session records 18 channels:
#
#   steady        60 seconds without a gap.
#   metered       GET /levels has readers, and the source goes away.
#   replugged     the source is destroyed and made again.
#   killed        the recorder is killed and started again.
#   disconnected  PipeWire closes the recorder's connection.
#   unlinked      one of the links to the recorder is destroyed.
#   tuned         a tuner hears the source too, and its process is paused.
#   resampled     the graph changes to 96 kHz.
#   restarted     PipeWire comes back, and the source a little later.
#   stalled       each sync of the outbox takes many seconds.
#   slow          each write is a little slower than the audio.
#   gone          PipeWire comes back without the source.
#   aligned       a second recorder joins the first, as for a song. Its
#                 samples are at the same places in its files.
set -euo pipefail
export LC_ALL=C

recorder=$1
smoke=$2
daemons=$3

# Fails when the image lacks the license notices of the third-party
# software in it.
"$(dirname "$0")/../../../notices/check.sh" "$recorder" usr/share/doc/rust/COPYRIGHT-library.html

run="recorder-smoke-$$"
runtime=/var/run/audio.liken.sh
source_name="smoke-interface"
work=$(mktemp -d)
stuck=
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  if [ -n "$stuck" ]; then kill -KILL "$stuck" 2> /dev/null || true; fi
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-source" "$run-recorder" "$run-song" \
    "$run-tuner" "$run-chords" "$run-tones" > /dev/null 2>&1 || true
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "$1" >&2
  for name in pipewire wireplumber source recorder; do
    echo "--- the log of $name" >&2
    docker logs --tail 40 "$run-$name" >&2 2>&1 || true
  done
  exit 1
}

docker volume create "$run" > /dev/null

# daemon NAME [ARGS...] starts one of the two daemons, as the pod of
# audio-operator does.
daemon() {
  name=$1
  shift
  docker run -d --name "$run-$name" -v "$run:$runtime" \
    --cap-drop ALL --cap-add SYS_NICE --security-opt no-new-privileges \
    -e PIPEWIRE_RUNTIME_DIR="$runtime" -e XDG_RUNTIME_DIR="$runtime" \
    --entrypoint "/usr/bin/$name" "$daemons" "$@" > /dev/null
}

# The daemon creates its socket before it can answer, and nothing tells a
# client when it will. So this tries again for as long as the startup
# probe of audio-operator's pod would.
start_daemons() {
  daemon pipewire
  for attempt in $(seq 10); do
    timeout 5 docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" \
      /usr/bin/pw-cli info 0 > /dev/null 2>&1 && break
    [ "$attempt" -lt 10 ] || fail "PipeWire never answered"
    sleep 1
  done
  daemon wireplumber --profile=main-embedded
}

# client NAME IMAGE ARGS... starts a program with the environment that a
# container with a claim for a Source gets.
client() {
  name=$1
  image=$2
  shift 2
  docker run -d --name "$run-$name" -v "$run:$runtime" \
    --user "$(id -u):$(id -g)" --cap-drop ALL --security-opt no-new-privileges \
    --read-only -v "$work:/work" -p 127.0.0.1::8080 \
    -e PIPEWIRE_REMOTE="$runtime/pipewire-0" -e PIPEWIRE_NODE="$source_name" \
    "${client_options[@]}" "$image" "$@" > /dev/null
  client_options=()
}
client_options=()

start_source() { client source "$smoke" play "$source_name"; }
stop() { docker rm -f "$run-$1" > /dev/null; }

# start_recorder [ARGS...] takes more arguments for docker run.
start_recorder() {
  client_options=("$@")
  client recorder "$recorder" record --session /work/session.json \
    --outbox /work/outbox --report /work/report
}

# start_tuner SOURCE CHANNEL... starts a tuner for some channels.
start_tuner() {
  heard=$1
  shift
  # A pod with a claim gets the node of a Sink here, and the tuner ignores it.
  client_options=(-e PIPEWIRE_NODE=another-node "${tuner_options[@]}")
  client tuner "$recorder" tuner --source "$heard" --source-node "$heard" "$@"
}
tuner_options=()

# wait_for FILTER [CLIENT] follows GET /state until a line matches a jq
# filter.
wait_for() {
  address=$(docker port "$run-${2:-recorder}" 8080/tcp)
  # Docker accepts connections before the recorder listens, so any error
  # of this first request is worth another try. Its answer is a 404.
  curl -s --retry 10 --retry-all-errors --max-time 60 -o /dev/null "http://$address/" \
    || fail "the recorder never listened"
  # curl fails when jq has its answer and stops reading.
  { curl -sN --max-time 90 "http://$address/state" || true; } \
    | jq -n --unbuffered "first(inputs | select($1))" > "$work/state" || true
  [ -s "$work/state" ] || fail "the recorder never reported $1"
}

# wait_for_levels FILTER follows GET /levels until a line matches.
# wait_for comes first, because it sets the address.
wait_for_levels() {
  { curl -sN --max-time 60 "http://$address/levels" || true; } \
    | jq -cn --unbuffered "first(inputs | select($1))" > "$work/levels" || true
  [ -s "$work/levels" ] || fail "no levels matched $1"
}

# take_levels FILE saves the next lines of GET /levels.
take_levels() {
  { curl -sN --max-time 60 "http://$address/levels" || true; } | head -n 160 > "$work/$1"
}

# check_levels FILE compares the lines with the levels that were played.
check_levels() {
  docker run --rm --user "$(id -u):$(id -g)" --network none -v "$work:/work" "$smoke" \
    levels "/work/$1" || fail "the levels are wrong"
}

# end CLIENT ends a recorder as the kubelet does.
end() {
  started=$(date +%s%N)
  docker stop --time 60 "$run-$1" > /dev/null
  milliseconds=$((($(date +%s%N) - started) / 1000000))
  code=$(docker inspect -f '{{.State.ExitCode}}' "$run-$1")
  [ "$code" = 0 ] || fail "the $1 ended with status $code"
  echo "the $1 finished $milliseconds ms after SIGTERM"
  docker logs "$run-$1" 2>&1 | sed 's/^/  /'
  stop "$1"
}

# archive FILE moves the session of a session file to the archive.
archive() {
  docker run --rm --user "$(id -u):$(id -g)" --cap-drop ALL --read-only --network none \
    -v "$work:/work" "$recorder" archive --session "/work/$1" \
    --outbox /work/outbox --archive /work/archive --report /work/report > /dev/null \
    || fail "the archive failed: $(cat "$work/report")"
}

# Ends the session and archives it, and checks what is in the archive.
# The argument is the gaps that the recording should have.
finish() {
  end recorder
  archive session.json
  [ -z "$(ls "$work/outbox")" ] || fail "the outbox still has files"
  docker run --rm --user "$(id -u):$(id -g)" --network none -v "$work:/work" "$smoke" \
    check /work/session.json /work/archive "$1" || fail "the recording is wrong"
  rm -rf "$work/archive"
}

# session NAME writes the session file of a new session, and makes the
# directories that the pod's volumes would be.
session() {
  echo "=== $1"
  mkdir -p "$work/outbox" "$work/archive"
  jq -n --arg name "$1" --arg source "$source_name" '{
    uid: "smoke-\($name)", name: $name, studio: "smoke", directory: "smoke/\($name)",
    tracks: [range(1; 19) | {name: "track-\(.)", channel: .}],
    wiring: {source: $source, channels: [range(1; 19) | {number: ., name: "track-\(.)"}]},
    groups: [], markers: []
  }' > "$work/session.json"
}

# in_pipewire ARGS... runs one of PipeWire's tools next to the daemon.
in_pipewire() {
  docker exec -e PIPEWIRE_RUNTIME_DIR="$runtime" "$run-pipewire" "$@"
}

# Prints what the recorder's process used since it started.
usage() {
  pid=$(docker inspect -f '{{.State.Pid}}' "$run-recorder")
  read -r -a stat < <(sed 's/.*) //' "/proc/$pid/stat")
  elapsed=$(ps -o etimes= -p "$pid" | tr -d ' ')
  ticks=$((stat[11] + stat[12]))
  echo "CPU: $((ticks * 1000 / $(getconf CLK_TCK))) ms in $elapsed s"
  grep -E '^(VmHWM|RssAnon|RssFile)' "/proc/$pid/status"
}

start_daemons
start_source

session steady
start_recorder
wait_for '.capturing and .frames >= 48000 * 60'
usage
finish ""

session metered
start_recorder
wait_for '.capturing and .frames >= 48000 * 2'
# A client that never reads must not slow the others down.
curl -sN "http://$address/levels" > /dev/null &
stuck=$!
kill -STOP "$stuck"
take_levels levels-1 &
other=$!
take_levels levels-2
wait "$other"
check_levels levels-1
check_levels levels-2
usage
stop source
wait_for_levels '.peaks == []'
start_source
wait_for_levels '.peaks | length == 18'
wait_for '.capturing and .gaps == 1'
wait_for '.frames >= 48000 * 25'
kill -KILL "$stuck"
wait "$stuck" 2> /dev/null || true
stuck=
finish signalLost

session replugged
start_recorder
wait_for '.capturing and .frames >= 48000 * 10'
stop source
wait_for '.reason == "SignalLost"'
sleep 3
start_source
wait_for '.capturing and .gaps == 1'
wait_for '.frames >= 48000 * 25'
finish signalLost

session killed
start_recorder
wait_for '.capturing and .frames >= 48000 * 5'
docker kill "$run-recorder" > /dev/null
stop recorder
sleep 3
start_recorder
wait_for '.capturing and .frames >= 48000 * 15'
finish recorderStopped

session disconnected
start_recorder
wait_for '.capturing and .frames >= 48000 * 5'
client_id=$(in_pipewire /usr/bin/pw-dump \
  | jq '.[] | select(.type == "PipeWire:Interface:Client"
      and .info.props["application.process.binary"] == "recorder") | .id')
in_pipewire /usr/bin/pw-cli destroy "$client_id" > /dev/null
wait_for '.capturing and .gaps == 1'
wait_for '.frames >= 48000 * 15'
finish connectionLost

session unlinked
start_recorder
# A stream whose links have lasted is replaced at once.
wait_for '.capturing and .frames >= 48000 * 8'
link_id=$(in_pipewire /usr/bin/pw-dump \
  | jq 'first(.[] | select(.type == "PipeWire:Interface:Link") | .id)')
in_pipewire /usr/bin/pw-cli destroy "$link_id" > /dev/null
wait_for '.capturing and .gaps == 1 and .gapFrames < 48000'
wait_for '.frames >= 48000 * 20'
finish signalLost

# The graph must not wait for a tuner that hangs, and the tuner hears the source
# again after that.
session tuned
start_tuner "$source_name" --channel 1=first --channel 18=last
wait_for '.state == "listening"' tuner
# The tuner has a stream only while somebody reads its state.
curl -sN "http://$address/state" > "$work/tuner" &
reader=$!
start_recorder
wait_for '.capturing and .frames >= 48000 * 2'
docker pause "$run-tuner" > /dev/null
wait_for '.frames >= 48000 * 12'
docker unpause "$run-tuner" > /dev/null
wait_for '.frames >= 48000 * 14'
end tuner
wait "$reader" || fail "the stream of the tuner was cut off"
jq -se 'last.state == "listening"' "$work/tuner" > /dev/null || fail "the tuner didn't come back"
finish ""

echo "=== tones"
client tones "$smoke" tones smoke-tones
start_tuner smoke-tones --channel 4=horn --channel 2=viola
wait_for '.plays' tuner
cat "$work/state"
jq -e '[.channels[].hertz // empty] | length > 0 and all(. as $hertz | any(440, 220; . - $hertz | fabs < 0.01))' \
  "$work/state" > /dev/null || fail "the pitch is wrong"
# Channels 2 to 6 are the tones of an A major chord, two of them a little too low.
client_options=(-e PIPEWIRE_NODE=another-node)
client chords "$recorder" chords --source smoke-tones --source-node smoke-tones --input guitar=2,3,4,5,6
wait_for '.inputs[0].now | .name == "A" and .sure' chords
# The chord has sounded since the first reader came, and no line says that it is still to come.
jq -e '(.time - .inputs[0].now.from) / 1e9 | . > 0 and . < 30' "$work/state" > /dev/null || fail "the time of the chord is wrong"
stop tones
wait_for '.state == "failed"' tuner
cat "$work/state"
wait_for '.inputs[0].now == null' chords
end chords
end tuner

session resampled
start_recorder
wait_for '.capturing and .frames >= 48000 * 5'
in_pipewire /usr/bin/pw-metadata -n settings 0 clock.force-rate 96000 > /dev/null
wait_for '.capturing and .gaps == 1'
wait_for '.frames >= 48000 * 30'
finish clockChanged
in_pipewire /usr/bin/pw-metadata -n settings 0 clock.force-rate 0 > /dev/null

session restarted
start_recorder
wait_for '.capturing and .frames >= 48000 * 5'
stop source
stop wireplumber
stop pipewire
wait_for '.reason == "Connecting"'
start_daemons
wait_for '.message | contains("no node named")'
start_source
wait_for '.capturing and .gaps == 1'
wait_for '.frames >= 48000 * 20'
finish connectionLost

session stalled
docker cp "$run-source:/slow_disk.so" "$work/slow_disk.so" > /dev/null
start_recorder -e LD_PRELOAD=/work/slow_disk.so -e SLOW_SYNC_US=500000
wait_for '.reason == "OutboxStalled"'
wait_for '.gaps >= 1'
finish recorderBehind+

session slow
# The 18 writes of a block take 54 ms, and a block lasts 21 ms.
start_recorder -e LD_PRELOAD=/work/slow_disk.so -e SLOW_WRITE_US=3000
wait_for '.capturing and (.message // "" | contains("falling behind"))'
wait_for '.reason == "OutboxStalled" and .gaps == 0'
# The writer is many seconds behind, and the levels aren't.
take_levels levels-1
check_levels levels-1
finish recorderBehind+

session gone
start_recorder
wait_for '.capturing and .frames >= 48000 * 5'
stop source
stop wireplumber
stop pipewire
wait_for '.reason == "Connecting"'
start_daemons
code=$(timeout 60 docker wait "$run-recorder" || echo "none, because it still runs")
[ "$code" = 1 ] || fail "got exit status $code, want 1"
echo "the recorder ended: $(cat "$work/report")"

stop recorder
# Nothing archived this session.
rm -rf "$work/outbox"

# field FILE KEY prints the first value of a key of a session.yaml.
field() { awk -v key="$2:" '$1 == key { print $2; exit }' "$1"; }

session aligned
jq '. + {logClock: true}' "$work/session.json" > "$work/asked.json"
mv "$work/asked.json" "$work/session.json"
start_source
start_recorder
wait_for '.capturing and .frames >= 48000 * 3'
jq --arg node "$source_name" 'del(.logClock) + {
  uid: "\(.uid)-play-along", directory: "\(.directory)/play-along", node: $node, alignTo: .uid
}' "$work/session.json" > "$work/song.json"
client song "$recorder" record --session /work/song.json --outbox /work/outbox --report /work/report-song
wait_for '.capturing and .frames >= 48000 * 15' song
end song
end recorder
archive session.json
archive song.json
[ -z "$(ls "$work/outbox")" ] || fail "the outbox still has files"
first="$work/archive/smoke/aligned" second="$work/archive/smoke/aligned/play-along"
grep -q '^  exact: true$' "$second/session.yaml" || fail "the alignment isn't exact"
silent=$(field "$second/session.yaml" lengthFrames)
frames=$(field "$second/session.yaml" frames)
header=$(($(field "$second/session.yaml" bytes) - frames * 3))
[ "$silent" -gt 0 ] && [ $((frames - silent)) -gt $((48000 * 5)) ] || fail "the song has $frames frames, and $silent are silent"
for track in $(seq 18); do
  cmp -i $((header + silent * 3)) -n $(((frames - silent) * 3)) "$first/track-$track.wav" "$second/track-$track.wav" \
    || fail "track-$track isn't in time with the session"
done
echo "$((frames - silent)) frames are at the same places after $silent silent ones"

echo "every recording is correct"
