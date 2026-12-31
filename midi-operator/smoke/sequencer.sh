#!/usr/bin/env bash
# Checks the image of a sequencer (the click, the drums, the bass, or the file
# player) before it ships.
#
# Usage: sequencer.sh <image>
#
#   <image>  the full reference of an image in the local Docker daemon
#
# It runs the image as the image's own user, without a network, on pipes in
# place of MIDI cables. It holds a C major chord for the bass, which the others
# don't read. It sends one bar of a count-in and one bar of a song, ends the
# container in the middle of a note, and reads what the synthesizer would get.
set -euo pipefail
export LC_ALL=C

image=$1
# The bass and the file player are silent in the count-in, and play few notes. The
# tunes of the file player have no drums, so it plays on channel 1.
least=4 channel=10
case "$image" in
*midi-operator-bass*) least=1 ;;
*midi-operator-file-player*) least=2 channel=1 ;;
esac

# notices/check.sh checks that the image has the license notices of its
# third-party software.
"$(dirname "$0")/../../notices/check.sh" "$image" \
	usr/share/doc/rust/COPYRIGHT-library.html

work=$(mktemp -d)
container=
trap '[ -z "$container" ] || docker rm -f "$container" >/dev/null; rm -rf "$work"' EXIT
chmod 755 "$work"

# The operator reads this file from the image.
container=$(docker create "$image")
docker cp "$container:/sequencer.yaml" "$work/sequencer.yaml"
docker rm "$container" >/dev/null
grep -q '^patterns:$' "$work/sequencer.yaml" \
	|| { echo "$image: /sequencer.yaml has no patterns"; exit 1; }

mkfifo -m 666 "$work/clock" "$work/out" "$work/chords"
# This side stays open for reading and writing, so it waits for nobody, and the
# keyboard doesn't end before the program does.
exec 3<>"$work/chords"
printf '\x90\x3C\x64\x90\x40\x64\x90\x43\x64' >&3
container=$(docker run --detach --network none --read-only --cap-drop ALL \
	--volume "$work:/midi" \
	--env MIDI_DEVICE_CLOCK=/midi/clock --env MIDI_DEVICE_OUT=/midi/out --env MIDI_CHANNEL_OUT=$channel \
	--env MIDI_DEVICE_CHORDS=/midi/chords \
	"$image")
# A shell that opens a pipe waits for the other side, so a container that
# doesn't start ends here at the timeout.
timeout 30 cat "$work/out" >"$work/notes" &
reader=$!

ticks() {
	for ((i = 0; i < $1; i++)); do
		printf '\xF8'
		sleep 0.005
	done
}
send() {
	# Time Signature 4/4, and the Bar Marker of the last bar of a count-in.
	printf '\xF0\x7F\x7F\x03\x02\x04\x04\x02\x18\x08\xF7\xF0\x7F\x7F\x03\x01\x00\x00\xF7'
	ticks 96
	# The same for bar 1, and Start.
	printf '\xF0\x7F\x7F\x03\x02\x04\x04\x02\x18\x08\xF7\xF0\x7F\x7F\x03\x01\x01\x00\xF7\xFA'
	ticks 25
	docker stop "$container" >/dev/null
}
export -f send ticks
export container
timeout 30 bash -c 'send >"$1"' send "$work/clock" \
	|| { echo "$image didn't read the clock:"; docker logs "$container"; exit 1; }
wait "$reader"
status=$(docker inspect --format '{{.State.ExitCode}}' "$container")
[ "$status" = 0 ] || { echo "$image ended with the status $status:"; docker logs "$container"; exit 1; }

# Three bytes make a note: 99 begins one on channel 10, and 89 ends one.
number=$(printf %x $((channel - 1)))
starts=$(od -An -v -tx1 -w3 "$work/notes" | grep -c "^ 9$number " || true)
ends=$(od -An -v -tx1 -w3 "$work/notes" | grep -c "^ 8$number " || true)
[ "$starts" -ge "$least" ] || { echo "$image played $starts notes, want $least or more"; exit 1; }
[ "$starts" = "$ends" ] || { echo "$image began $starts notes and ended $ends"; exit 1; }
echo "$image played $starts notes and ended each of them"
