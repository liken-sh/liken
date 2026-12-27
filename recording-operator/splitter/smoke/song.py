#!/usr/bin/env python3
"""The song of the smoke check, and the check of what came back.

Usage:
  song.py write <song>              Write the 18 channels that the mixer sends
  song.py check <song> <sink> <node>
                                    Compare the song with what the Sink
                                    played and with what liken.play-along had

Every file has 32-bit floats at 48 kHz, one frame after another. The song is
on the channels 17 and 18.
"""

import array
import random
import sys

RATE = 48000
SILENCE, MUSIC = 5 * RATE, 40 * RATE
CHANNELS, SONG, RETURN = 18, 16, 14
# The first part of smoke/shares.py has half of the song.
NODE_CHANNELS = 6

# run.sh takes the part out 20 seconds after the player heard the first note.
EXACT = 15 * RATE
END = 5 * RATE
TOLERANCE = 0.01


def music():
    """Noise without high notes, because a model at 44.1 kHz has none."""
    random.seed(1)
    slow = [0.0] * 4
    for _ in range(MUSIC):
        sample = random.uniform(-1, 1)
        for index, last in enumerate(slow):
            slow[index] = sample = last + 0.2 * (sample - last)
        yield sample


def write(path):
    song = array.array("f", bytes(4 * CHANNELS * (2 * SILENCE + MUSIC)))
    left = array.array("f", music())
    first, last = SILENCE * CHANNELS, (SILENCE + MUSIC) * CHANNELS
    song[first + SONG : last : CHANNELS] = left
    song[first + SONG + 1 : last : CHANNELS] = array.array("f", (-s for s in left))
    # Another instrument, which must not come back.
    song[3::CHANNELS] = array.array("f", [0.25]) * (len(song) // CHANNELS)
    with open(path, "wb") as file:
        song.tofile(file)


def read(path):
    samples = array.array("f")
    with open(path, "rb") as file:
        samples.frombytes(file.read())
    return samples


def first_sound(samples):
    return next(index for index, sample in enumerate(samples) if sample)


def is_near(got, want, share):
    return all(abs(g - share * w) < TOLERANCE for g, w in zip(got, want, strict=True))


def check(song_path, sink_path, node_path):
    song, sink, node = read(song_path), read(sink_path), read(node_path)
    failures = []

    def expect(is_right, message):
        print(("ok    " if is_right else "WRONG ") + message)
        if not is_right:
            failures.append(message)

    for side, name in enumerate(["left", "right"]):
        first = SILENCE * CHANNELS
        want = song[first + SONG + side :: CHANNELS][:MUSIC]
        heard = sink[RETURN + side :: CHANNELS]
        heard = heard[first_sound(heard) :][:MUSIC]
        expect(heard[:EXACT] == want[:EXACT], f"{name}: the Sink plays an exact copy")
        expect(
            len(heard) == MUSIC and is_near(heard[-END:], want[-END:], 0.5),
            f"{name}: without the part, the Sink plays the rest in time",
        )
        whole = node[side::NODE_CHANNELS]
        start = first_sound(whole)
        expect(whole[start:][:MUSIC] == want, f"{name}: the node has the whole song")
        part = node[2 + side :: NODE_CHANNELS][start:][:MUSIC]
        expect(is_near(part, want, 0.5), f"{name}: the node has the part in time")
    others = [c for c in range(CHANNELS) if c not in (RETURN, RETURN + 1)]
    expect(
        not any(any(sink[channel::CHANNELS]) for channel in others),
        "the other channels of the Sink are silent",
    )
    return 1 if failures else 0


if sys.argv[1] == "write":
    write(sys.argv[2])
else:
    sys.exit(check(*sys.argv[2:]))
