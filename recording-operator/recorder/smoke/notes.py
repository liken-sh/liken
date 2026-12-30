"""Plays notes into the FIFO of notes.sh, and finds them in the MIDI file.

`notes.py play WORK COUNT` plays notes and keeps the time of each one.
`notes.py check WORK` compares those times with the frames in the file.
"""

import json
import sys
import time
from pathlib import Path

RATE = 48_000

# A FIFO has no time of its own for a byte, so the recorder reads the clock after it
# woke up.
LATEST = RATE // 100


def play(work: Path, count: int) -> None:
    with (work / "drums").open("wb", buffering=0) as cable, (work / "played").open("a") as log:
        for number in range(count):
            log.write(f"{time.monotonic_ns()}\n")
            cable.write(bytes([0x99, 36 + number, 100]))
            time.sleep(0.12)
            cable.write(bytes([0x89, 36 + number, 0]))
            time.sleep(0.13)


def starts(midi: bytes) -> list[int]:
    """Returns the tick of each note that starts. One tick is one frame."""
    found = []
    at = 14
    while at < len(midi):
        end = at + 8 + int.from_bytes(midi[at + 4 : at + 8])
        at, tick = at + 8, 0
        while at < end:
            delta, at = number(midi, at)
            tick += delta
            status = midi[at]
            if status == 0xFF:
                length, at = number(midi, at + 2)
                at += length
                continue
            if status & 0xF0 == 0x90 and midi[at + 2]:
                found.append(tick)
            at += 2 if status & 0xF0 in (0xC0, 0xD0) else 3
    return sorted(found)


def number(midi: bytes, at: int) -> tuple[int, int]:
    value = 0
    while True:
        byte = midi[at]
        value, at = value << 7 | byte & 0x7F, at + 1
        if byte < 0x80:
            return value, at


def check(work: Path) -> None:
    clock = json.loads((work / "clock").read_text())["clock"]
    played = [int(line) for line in (work / "played").read_text().split()]
    wanted = [clock["frame"] + (at - clock["nanoseconds"]) * RATE / 1e9 for at in played]
    found = starts((work / "archive/room/smoke/pods/drums.mid").read_bytes())
    if len(found) != len(wanted):
        sys.exit(f"the file has {len(found)} notes, want {len(wanted)}")
    late = [is_at - should_be for is_at, should_be in zip(found, wanted)]
    print(f"{len(found)} notes are {min(late) / 48:.2f} to {max(late) / 48:.2f} ms after they were played")
    if min(late) < -RATE // 1000 or max(late) > LATEST:
        sys.exit("that is too far away")


if __name__ == "__main__":
    work = Path(sys.argv[2])
    play(work, int(sys.argv[3])) if sys.argv[1] == "play" else check(work)
