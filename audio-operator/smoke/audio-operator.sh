#!/usr/bin/env bash
# Checks that the audio-operator image contains every file that
# PipeWire and WirePlumber load at runtime, before the image ships.
#
# Usage: audio-operator.sh <image>
#
#   <image>  the full reference of the audio-operator image, for
#            example ghcr.io/liken-sh/audio-operator:2026.10.02-001.
#            The image must be in the local Docker daemon.
#
# The runner needs `jq` for the PipeWire graph and passwordless `sudo`
# to read /proc/<pid>/maps of the daemons.
#
# PipeWire and WirePlumber open their modules by file name, so ldd
# does not list them and go test does not cover them. This check
# starts both daemons, reads the files that the running processes
# mapped, and fails on any mapped file that is not in the image.
#
# The runner needs no sound card. PipeWire without a card still loads
# every module its configuration names, which are the modules this
# image exists to ship. The exception is `libspa-alsa.so`, which is
# loaded only when a card exists, so the check looks for it by name.
#
# The check also looks for these files by name, because no process in
# this run maps them:
#
# - The bluez5 plugin, its SBC codec, and its quirks database
#   (bluez-hardware.conf). WirePlumber here has no Bluetooth fragment
#   and no media bus, but in a pod that has both it opens all three.
# - `pw-top`, `pw-cli`, and `pw-metadata`, which a person runs with
#   `kubectl exec` while debugging.
# - `flac`, `opusenc`, and `libstdbuf.so`, which the capture server runs
#   for each tap. `libstdbuf.so` is loaded through `LD_PRELOAD`, so ldd
#   does not find it either. A tap without it succeeds too, but its sound
#   arrives late.
# - PipeWire's rt module. This run maps it, but pipewire.conf loads it
#   only when the file exists, so an image without it would pass the
#   check of mapped files and run PipeWire at normal priority.
#
# PipeWire runs with the capabilities that the pod gives it, all
# dropped and SYS_NICE added, and the check fails unless its data
# thread runs at SCHED_FIFO. That shows that the rt module loads and
# that the capability is enough for it.
#
# The check also runs the hook that the container runtime runs for a
# claim with realtime priority, and fails unless the hook raises the
# limit of a container's process that has none.
#
# The two daemons run in separate containers that share one volume, as
# in the pod, and each is the child of /audio-daemons. The check writes a
# new drop-in, and fails unless both daemons start again inside their
# containers. Then it kills PipeWire, and fails unless the container ends
# with the status 137. The image has no shell, so each container runs a
# binary directly.
set -euo pipefail
export LC_ALL=C

image=$1

# Fails when the image lacks the license notices of the third-party
# software in it. See notices/check.sh.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/go/LICENSE usr/share/doc/rust/COPYRIGHT-library.html
runtime=/var/run/audio.liken.sh

# Each container and the volume are named with this run's PID, so runs
# on one workstation do not collide, and the trap removes them if the
# script fails part way.
run="audio-smoke-$$"
work=$(mktemp -d)
reader=
# shellcheck disable=SC2329 # the EXIT trap below calls it
cleanup() {
  docker rm -f "$run-pipewire" "$run-wireplumber" "$run-probe" "$run-capture" "$run-graph" > /dev/null 2>&1 || true
  if [ -n "$reader" ]; then
    # Let jq exit even if it filled the pipe after the last check.
    exec {events}<&-
    wait "$reader" || true
  fi
  docker volume rm "$run" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# The path of every file in the image, as a process inside the
# container sees it.
container=$(docker create "$image")
docker export "$container" | tar -t | sed 's|^|/|; s|/$||' | sort -u > "$work/image-files.txt"
docker rm "$container" > /dev/null

for path in \
  /audio-daemons \
  /audio-capture \
  /allow-realtime \
  /usr/bin/pipewire \
  /usr/bin/wireplumber \
  /usr/bin/pw-dump \
  /usr/bin/wpctl \
  /usr/bin/pw-top \
  /usr/bin/pw-cli \
  /usr/bin/pw-metadata \
  /usr/bin/flac \
  /usr/bin/opusenc \
  /usr/libexec/coreutils/libstdbuf.so \
  /usr/lib/x86_64-linux-gnu/spa-0.2/alsa/libspa-alsa.so \
  /usr/lib/x86_64-linux-gnu/spa-0.2/bluez5/libspa-bluez5.so \
  /usr/lib/x86_64-linux-gnu/spa-0.2/bluez5/libspa-codec-bluez5-sbc.so \
  /usr/share/spa-0.2/bluez5/bluez-hardware.conf \
  /usr/share/wireplumber/scripts/liken/restore-device-ports.lua \
  /usr/lib/x86_64-linux-gnu/pipewire-0.3/libpipewire-module-rt.so
do
  grep -qx "$path" "$work/image-files.txt" \
    || { echo "the image has no $path"; exit 1; }
done

docker volume create "$run" > /dev/null
# start NAME BINARY [ARGS...] runs BINARY from the image in a
# container named $run-NAME, with the shared runtime volume. The
# options in the array named by $docker_options, when set, go to
# docker run.
start() {
  name=$1
  shift
  docker run -d --name "$run-$name" -v "$run:$runtime" \
    -e PIPEWIRE_RUNTIME_DIR="$runtime" -e XDG_RUNTIME_DIR="$runtime" \
    "${docker_options[@]}" \
    --entrypoint "$1" "$image" "${@:2}" > /dev/null
}
docker_options=()
# Runs one client to completion, and succeeds only if it exits 0
# within 20 seconds. A client that never returns is a failure this
# check must catch, so the wait has a limit.
probe() {
  docker rm -f "$run-probe" > /dev/null 2>&1 || true
  start probe "$@"
  code=$(timeout 20 docker wait "$run-probe" || echo unfinished)
  docker rm -f "$run-probe" > /dev/null
  [ "$code" = 0 ]
}
# The pod's startup probe is the same command. Until PipeWire answers,
# there is no event stream to follow.
pipewire_answers() {
  for attempt in $(seq 10); do
    probe /usr/bin/pw-cli info 0 && return 0
    if [ "$attempt" -lt 10 ]; then sleep 2; fi
  done
  return 1
}
# daemon NAME prints the process id of the daemon in the container
# $run-NAME, which is the one child of the container's first process.
daemon() {
  pgrep -P "$(docker inspect -f '{{.State.Pid}}' "$run-$1")"
}

# A probe that passes with no PipeWire would start the operator too soon.
if probe /usr/bin/pw-cli info 0; then
  echo "pw-cli exited with 0 and no PipeWire runs"
  exit 1
fi

mkdir "$work/drop-ins"
docker_options=(--cap-drop ALL --cap-add SYS_NICE --security-opt no-new-privileges
  -v "$work/drop-ins:/etc/pipewire/pipewire.conf.d:ro")
start pipewire /audio-daemons pipewire
docker_options=()
pipewire_answers \
  || { docker logs "$run-pipewire"; echo "pw-cli never connected"; exit 1; }

# A container that holds a claim can run as any user.
docker_options=(--user 1000:1000 --cap-drop ALL)
probe /usr/bin/pw-cli info 0 \
  || { echo "a client that isn't root could not connect to PipeWire"; exit 1; }
docker_options=()

# Follow the initial graph and its updates on one connection. Docker
# replays any updates that arrived before the log reader attached.
# wpctl can read the graph even when WirePlumber has never connected.
start graph /usr/bin/pw-dump -m
exec {events}< <(
  timeout -k 5 150 docker logs -f "$run-graph" | jq --unbuffered -r '
    .[] |
    if .type == "PipeWire:Interface:Client" then
      "client \(.info.props["application.process.binary"])"
    elif .type == "PipeWire:Interface:Node" then
      .info.props["node.name"] as $name |
      "node \($name)", "\(.info.state) \($name)"
    else empty end'
)
reader=$!
wait_for() {
  timeout 10 grep -Fxq "$1" <&"$events"
}

start wireplumber /audio-daemons wireplumber --profile=main-embedded
wait_for "client wireplumber" \
  || { docker logs "$run-wireplumber"; echo "WirePlumber never joined the graph"; exit 1; }
probe /usr/bin/wpctl status \
  || { docker logs "$run-wireplumber"; echo "wpctl did not read the graph"; exit 1; }

# The file list above shows that these tools are in the image, and a
# run against the live graph shows that their libraries are too:
# `pw-top` needs `libncursesw` and `libtinfo`, and `pw-cli` needs
# `libreadline` and `libtinfo`. `pw-top -b` writes plain lines and
# calls no terminfo routine, so it needs no terminal or `TERM`, and
# `-n 1` makes it stop after one reading.
probe /usr/bin/pw-top -b -n 1 \
  || { echo "pw-top did not read the graph"; exit 1; }
probe /usr/bin/pw-cli info 0 \
  || { echo "pw-cli did not read the core"; exit 1; }
probe /usr/bin/pw-metadata -n settings \
  || { echo "pw-metadata did not read the settings"; exit 1; }

# The runner has no sound card, so the graph has no sink, and a
# capture stream with nothing to link to fails with "no target node
# available". The null sink from the support plugin needs no hardware
# and has monitor ports like any sink, so the capture server below taps it
# like a real sink. `object.linger` keeps the
# node after `pw-cli` exits.
probe /usr/bin/pw-cli create-node adapter \
  '{ factory.name=support.null-audio-sink node.name=gate-sink media.class=Audio/Sink object.linger=true audio.position=[FL FR] }' \
  || { docker logs "$run-pipewire"; echo "pw-cli did not create the null sink"; exit 1; }
wait_for "node gate-sink" || {
  docker logs "$run-pipewire"
  echo "the null sink never appeared in the graph"
  exit 1
}

# The capture server takes the sink's monitor ports with the client library
# of PipeWire, and runs each encoder. A tap of each format shows that the
# image has every library and module that they open. Only a client with the
# certificate of audio-api reaches the server, so the check makes an
# authority with a leaf for each of the two. curl has to have an OpenSSL of
# 3.5 or newer, which knows the hybrid key exchange groups.
certificates="$work/certificates"
mkdir "$certificates"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -days 1 \
  -subj /CN=authority -keyout "$certificates/ca.key" -out "$certificates/ca.pem" 2> /dev/null
# leaf NAME SAN writes NAME.key and NAME.pem, signed by the authority.
leaf() {
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -subj "/CN=$1" \
    -keyout "$certificates/$1.key" -out "$certificates/$1.csr" 2> /dev/null
  openssl x509 -req -days 1 -in "$certificates/$1.csr" \
    -CA "$certificates/ca.pem" -CAkey "$certificates/ca.key" \
    -extfile <(echo "subjectAltName=$2") -out "$certificates/$1.pem" 2> /dev/null
}
leaf node DNS:node-1.audio-capture
leaf api URI:spiffe://audio.liken.sh/ns/liken-system/sa/audio-api
cat "$certificates/node.key" "$certificates/node.pem" > "$certificates/credentials.pem"
chmod -R a+rX "$certificates"
docker_options=(-p 127.0.0.1::9201 --cap-drop ALL
  -v "$certificates:/var/run/secrets/audio.liken.sh/api:ro")
start capture /audio-capture
docker_options=()
port=$(docker port "$run-capture" 9201/tcp | sed 's/.*://')
# capture FORMAT MAGIC takes half a second of the sink, and checks that the
# file starts with the mark of its format.
capture() {
  curl -fsS --retry 10 --retry-connrefused --retry-all-errors --retry-delay 1 --max-time 60 \
    --cacert "$certificates/ca.pem" --cert "$certificates/api.pem" --key "$certificates/api.key" \
    --resolve "node-1.audio-capture:$port:127.0.0.1" \
    --data "{\"node\": \"gate-sink\", \"direction\": \"sink\", \"format\": \"$1\", \"beginSeconds\": 0, \"endSeconds\": 0.5}" \
    -o "$work/tap.$1" "https://node-1.audio-capture:$port/capture" \
    && [ "$(head -c 4 "$work/tap.$1")" = "$2" ] && return 0
  docker logs "$run-capture"
  echo "the capture server did not record the sink as $1"
  return 1
}
capture wav RIFF
capture flac fLaC
capture opus OggS

# `wpctl` connects to PipeWire, not to WirePlumber, so it succeeds
# even when WirePlumber has exited, and the daemons' maps are read
# only after this check that both still run.
for name in pipewire wireplumber; do
  [ "$(docker inspect -f '{{.State.Running}}' "$run-$name")" = true ] \
    || { docker logs "$run-$name"; echo "$name is not running"; exit 1; }
done

# ps reads the scheduling class of each thread from /proc, and FF is
# SCHED_FIFO. PipeWire names its realtime thread data-loop.0.
pid=$(daemon pipewire)
ps -L -o cls=,comm= -p "$pid" | grep -E '^ *FF +data-loop' >/dev/null || {
  ps -L -o tid,cls,rtprio,ni,comm -p "$pid"
  docker logs "$run-pipewire"
  echo "PipeWire's data thread does not run at SCHED_FIFO"
  exit 1
}

# The hook runs as root with the machine's process ids, and reads the
# container's process id from the state on its standard input. Any
# process can stand for the consumer's, and WirePlumber's has no
# realtime limit of its own.
pid=$(daemon wireplumber)
printf '{"pid": %s}' "$pid" | docker run --rm -i --pid=host \
  --cap-drop ALL --cap-add SYS_RESOURCE \
  --entrypoint /allow-realtime "$image"
grep -Eq '^Max realtime priority +83 +83 *$' "/proc/$pid/limits" || {
  cat "/proc/$pid/limits"
  echo "the hook did not raise the realtime limit of the process $pid"
  exit 1
}

# /proc/<pid>/maps shows paths as the process sees them, so they match
# the image's file list. The filter drops the shared volume and the
# kernel's pseudo-filesystems, which are not in the image. grep exits 1
# when it selects no line, and pipefail would then end the script
# before the "mapped nothing" message below, so the filter accepts
# that exit.
missing=0
for name in pipewire wireplumber; do
  pid=$(daemon "$name")
  sudo awk '$6 ~ /^\// { print $6 }' "/proc/$pid/maps" \
    | { grep -Ev "^/memfd:|^/(dev|proc|sys)/|^$runtime/" || true; } \
    | sort -u > "$work/maps-$name.txt"
  echo "$name mapped $(wc -l < "$work/maps-$name.txt") files"
  [ -s "$work/maps-$name.txt" ] || { echo "$name mapped nothing"; exit 1; }
  if comm -23 "$work/maps-$name.txt" "$work/image-files.txt" | grep .; then
    echo "$name mapped files the image does not contain"
    missing=1
  fi
done
[ "$missing" = 0 ] || exit 1

# The probe of WirePlumber's container passes on a machine whose claim has
# no Bluetooth media bus.
probe /audio-daemons endpoints-registered \
  || { echo "the probe of WirePlumber fails without a media bus"; exit 1; }

# A drop-in that is newer than PipeWire's socket is a new channel layout.
# PipeWire restarts to load it, and WirePlumber follows, and both containers
# keep running.
pipewire=$(daemon pipewire)
wireplumber=$(daemon wireplumber)
echo '# a new layout' > "$work/new.conf"
chmod 644 "$work/new.conf"
mv "$work/new.conf" "$work/drop-ins/60-liken-outputs.conf"
# new_daemon NAME PID waits until the container $run-NAME has another
# daemon than the one with the process id PID.
new_daemon() {
  for _ in $(seq 50); do
    now=$(daemon "$1" || true)
    if [ -n "$now" ] && [ "$now" != "$2" ]; then return 0; fi
    sleep 0.2
  done
  docker logs "$run-$1"
  echo "$1 did not start again after a new drop-in"
  return 1
}
new_daemon pipewire "$pipewire"
new_daemon wireplumber "$wireplumber"
pipewire_answers \
  || { docker logs "$run-pipewire"; echo "PipeWire does not answer after its restart"; exit 1; }

# A crash ends the container with PipeWire's status, and the kubelet
# starts the container again.
sudo kill -KILL "$(daemon pipewire)"
code=$(timeout 20 docker wait "$run-pipewire" || echo unfinished)
[ "$code" = 137 ] || {
  docker logs "$run-pipewire"
  echo "the container of a killed PipeWire ended with $code, not with 137"
  exit 1
}
