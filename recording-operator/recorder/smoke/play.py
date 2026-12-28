"""Writes the songs of play.sh, and checks where their sounds were recorded.

Usage: play.py write|check DIRECTORY
"""

import array
import json
import math
import random
import struct
import sys
from pathlib import Path

# The most that a sound can be off, in milliseconds.
MOST = 1.0

# The length of the cable in smoke/mixer.rs, in frames.
TRIP = 2400

# The seconds of a layer's file, and where its blips are.
LENGTH = 200


def click(rate, hertz):
    """The click of src/player/click.rs."""
    samples = []
    for index in range(int(rate * 0.045)):
        time = index / rate
        turn = math.tau * hertz * time
        body = math.sin(turn) * math.exp(-130 * time)
        knock = 0.4 * math.sin(2.72 * turn) * math.exp(-300 * time)
        samples.append(min(time / 0.0004, 1) * (body + knock) * 0.21)
    return samples


def wav(path, rate, samples):
    data = b"".join(
        int(sample * 8388607).to_bytes(3, "little", signed=True) for sample in samples
    )
    size = 72 + len(data)
    head = b"RIFF" + struct.pack("<I", size) + b"WAVEJUNK" + struct.pack("<I", 28) + bytes(28)
    head += b"fmt " + struct.pack("<IHHIIHH", 16, 1, 1, rate, rate * 3, 3, 24)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(head + b"data" + struct.pack("<I", len(data)) + data)


def read(path):
    data = path.read_bytes()[80:]
    # The highest two bytes are enough to find a click.
    samples = array.array("h")
    high = bytearray(len(data) // 3 * 2)
    high[0::2] = data[1::3]
    high[1::2] = data[2::3]
    samples.frombytes(bytes(high))
    return samples


def layer_file(path, rate):
    """Silence with a click at the end of the first quarter of each second."""
    second = [0.0] * rate
    sound = click(rate, 1047)
    second[rate // 4 : rate // 4 + len(sound)] = sound
    wav(path, rate, second * 20)


def write(work):
    layer_file(work / "outbox/near/guitar.wav", 48000)
    layer_file(work / "archive/room/monday/guitar.wav", 44100)
    noise = random.Random(1)
    second = [noise.uniform(-0.5, 0.5) for _ in range(48000)]
    for side in ("left", "right"):
        wav(work / f"outbox/heavy/{side}.wav", 48000, second * LENGTH)

    def song(name, rate, layers):
        load = {
            "song": name,
            "generation": 1,
            "sampleRate": rate,
            "recordings": [
                {"uid": "near", "sampleRate": 48000, "frames": 960000},
                {"uid": "far", "sampleRate": 44100, "frames": 882000, "directory": "room/monday"},
                {
                    "uid": "heavy",
                    "sampleRate": 48000,
                    "frames": 48000 * LENGTH,
                    "directory": "room/heavy",
                },
            ],
            "layers": layers,
        }
        (work / f"{name}.json").write_text(json.dumps(load))

    for rate in (44100, 48000, 96000):
        song(f"click-{rate}", rate, [])
    both = [{"name": "guitar", "left": 1, "right": 1}]
    # The clicks of the first layer are at the start of each second of the song,
    # and the ones of the second layer half a second later.
    pieces = [
        {"recording": "near", "tracks": both, "from": 12000, "frames": 432000, "at": 0},
        {"recording": "far", "tracks": both, "from": 11025, "frames": 396900, "at": 24000},
    ]
    song("layers", 48000, [{"id": f"l{n}", "pieces": [p]} for n, p in enumerate(pieces)])
    stereo = [{"name": "left", "left": 1, "right": 0}, {"name": "right", "left": 0, "right": 1}]
    piece = {"recording": "heavy", "tracks": stereo, "from": 0, "at": 0}
    piece["frames"] = 48000 * (LENGTH - 1)
    song("heavy", 48000, [{"id": f"l{n}", "pieces": [piece]} for n in range(1, 9)])

    session = {
        "uid": "smoke",
        "name": "smoke",
        "studio": "smoke",
        "directory": "smoke",
        "tracks": [{"name": f"track-{n}", "channel": n} for n in range(1, 19)],
        "wiring": {"source": "smoke-inputs", "channels": []},
        "groups": [],
        "markers": [],
    }
    (work / "session.json").write_text(json.dumps(session))


def best(samples, near, reach, sounds):
    """The frame around `near` at which one of the sounds is, and which one."""

    def likeness(at, sound):
        heard = samples[at : at + len(sound)]
        return sum(a * b for a, b in zip(sound, heard))

    first = max(near - reach, 0)
    # Only the frames right after silence can begin a click.
    start = next((i for i in range(first, near + reach) if abs(samples[i]) > 20), None)
    if start is None:
        return None
    around = range(max(start - 12, 0), start + 6)
    _, at, number = max(
        (likeness(at, sound), at, number)
        for at in around
        for number, sound in enumerate(sounds)
    )
    return at, number


def check(work):
    samples = {side: read(work / f"outbox/smoke/track-{side}.wav") for side in (15, 16)}
    assert samples[15] == samples[16], "the two sides differ"
    other = read(work / "outbox/smoke/track-14.wav")
    assert not any(other), "another channel has a sound"
    sounds = [click(48000, hertz)[:480] for hertz in (1568, 1047)]
    is_right = True
    for number, line in enumerate((work / "takes").read_text().splitlines(), 1):
        take = json.loads(line)
        load = json.loads((work / f"{take['song']}.json").read_text())
        rate, state, clock = load["sampleRate"], take["state"], take["clock"]
        assert len(state["anchors"]) == 1, state
        anchor = state["anchors"][0]
        assert (anchor["id"], anchor["cookie"]) == (clock["id"], clock["cookie"])
        # The place is where a frame of the files belongs, so this turns the
        # contract's formula around.
        frame = lambda place: (
            clock["frame"]
            + anchor["position"]
            - clock["position"]
            + TRIP
            + (place - anchor["at"]) * 48000 / rate
        )
        beat = rate / 2 if load["layers"] else rate * 60 / take["bpm"]
        first = 0 if load["layers"] else math.ceil(-2 * rate / beat)
        last = math.floor((state["at"] - rate / 10) / beat)
        errors = []
        for index in range(first, last + 1):
            place = round(index * beat)
            near = round(frame(place))
            found = best(samples[15], near, 3000, sounds)
            assert found, f"take {number}: no sound at beat {index}"
            at, sound = found
            if not load["layers"]:
                assert sound == (index % 4 != 0), f"take {number}: beat {index} has a wrong sound"
            errors.append((at - frame(place)) / 48)
        worst = max(errors, key=abs)
        jitter = (max(errors) - min(errors)) * 48
        is_right &= abs(worst) < MOST
        print(
            f"take {number}, {take['song']}: {len(errors)} sounds, {worst:+.3f} ms off,"
            f" {jitter:.1f} frames from one to another, doubt {anchor['doubt']} ms,"
            f" dropouts {state.get('dropouts', [])}"
        )
    return is_right


if sys.argv[1] == "write":
    write(Path(sys.argv[2]))
elif not check(Path(sys.argv[2])):
    sys.exit(1)
