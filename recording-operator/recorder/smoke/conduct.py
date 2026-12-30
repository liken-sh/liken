"""The other side of conduct.sh: follow-clock, and a program on the cable.

Usage: conduct.py <directory> steady <bars>
       conduct.py <directory> chords <beats per minute> <seconds>
       conduct.py <directory> broken <command>...
       conduct.py <directory> ending|gone <command>...

steady plays that many bars with two tempos and two meters, and compares each
tick with the frame that the state promises. chords plays one tempo without a
loop and then with one that changes in each bar, and compares the ticks of the
two. broken runs the command in the
middle of a bar, and wants every tick at its time. A clock that counted the
time of the break too is no new one. ending and gone run the command in
the middle of a bar, and want a Stop.
"""

import json
import os
import select
import socket
import statistics
import subprocess
import sys
import threading
import time

TICK, START, STOP = 0xF8, 0xFA, 0xFC
RATE = 48_000


class Cable:
    """Reads the FIFO on a thread of its own, with the time of each byte."""

    def __init__(self, path):
        self.file = os.open(path, os.O_RDWR | os.O_NONBLOCK)
        while select.select([self.file], [], [], 0)[0]:
            os.read(self.file, 4096)
        self.heard = []
        threading.Thread(target=self.read, daemon=True).start()

    def read(self):
        while True:
            select.select([self.file], [], [])
            now = time.monotonic_ns()
            self.heard.extend((now, byte) for byte in os.read(self.file, 4096))

    def times(self, wanted):
        return [now for now, byte in self.heard if byte == wanted]


class Conductor:
    def __init__(self, path):
        for _ in range(50):
            try:
                self.socket = socket.socket(socket.AF_UNIX)
                self.socket.connect(path)
                break
            except OSError:
                time.sleep(0.1)
        self.socket.settimeout(20)
        self.lines = self.socket.makefile()
        self.state = json.loads(self.lines.readline())
        self.bars = []

    def send(self, **command):
        self.socket.sendall(json.dumps(command).encode() + b"\n")

    def wait(self, wanted):
        while not wanted(self.state):
            line = self.lines.readline()
            assert line, f"the conductor left after {self.state}"
            self.state = json.loads(line)
            assert "refused" not in self.state, self.state
            bar = self.state.get("bar")
            if bar and bar not in self.bars:
                self.bars.append(bar)

    def wait_for_bar(self, number):
        self.wait(lambda state: state["state"] != "starting" and state["bar"]["number"] >= number)

    def start(self, beats_per_minute):
        self.send(do="start", run=str(time.time_ns()), beatsPerMinute=beats_per_minute, beats=4, unit=4)
        began = time.monotonic_ns()
        self.wait(lambda state: state["state"] == "running")
        return (time.monotonic_ns() - began) / 1e6


def promised(changes, count):
    frames = []
    # The last entry is the end of the run.
    changes, last = changes[:-1], changes[-1]
    assert last["end"] and "bar" not in last, last
    for index, change in enumerate(changes):
        end = (changes + [last])[index + 1]["position"]
        length = RATE * 60 / change["beatsPerMinute"] / (96 / change["unit"])
        tick = 0
        while len(frames) < count:
            frame = change["position"] + round(tick * length)
            if frame >= end:
                break
            frames.append(frame)
            tick += 1
    return frames


def lateness(cable, conductor, begin):
    """How long each tick came after its frame, in milliseconds."""
    ticks = cable.times(TICK)
    frames = promised(conductor.state["changes"][begin:], len(ticks))
    # The clock of the Sink is a timer of this machine, so one number says where
    # it began.
    zero = statistics.median(bar["nanoseconds"] - bar["position"] * 1e9 / RATE for bar in conductor.bars)
    assert len(frames) == len(ticks), "want the end after the last tick"
    return [(at - zero - frame * 1e9 / RATE) / 1e6 for at, frame in zip(ticks, frames)]


def describe(late):
    late = sorted(late)
    return (
        f"least {late[0]:.3f}, median {statistics.median(late):.3f}, "
        f"99% {late[int(len(late) * 0.99)]:.3f}, most {late[-1]:.3f}"
    )


def chords(cable, conductor, beats_per_minute, seconds):
    a_minor, f, c, g = [9, 9, 3, 7, 0], [5, 5, 4, 7, 0], [0, 0, 4, 7, 0], [7, 7, 4, 7, 0]
    bars = max(3, round(seconds * beats_per_minute / 60 / 4))
    for has_loop in False, True:
        cable.heard.clear()
        conductor.bars.clear()
        begin = len(conductor.state.get("changes", []))
        loop = [[a_minor], [f], [c, g], []]
        conductor.send(do="loop", bars=loop if has_loop else [])
        conductor.start(beats_per_minute)
        for bar in range(1, bars):
            conductor.wait_for_bar(bar)
            if has_loop:
                # Three bars are said again after this, in ticks one after another.
                loop.append(loop.pop(0))
                conductor.send(do="loop", bars=loop)
        conductor.send(do="stop")
        conductor.wait(lambda state: state["state"] == "stopped")
        assert "reason" not in conductor.state, conductor.state
        time.sleep(0.1)
        heard = bytes(byte for _, byte in cable.heard if byte < 0xF8)
        messages = heard.count(b"\xf0\x7d\x6c\x6b\x01")
        assert (messages > bars) if has_loop else (messages == 0), messages
        late = lateness(cable, conductor, begin)
        what = f"with {messages} messages" if has_loop else "without a loop"
        print(f"{beats_per_minute} bpm, {len(late)} ticks {what}. After their frame, in ms: {describe(late)}")
        if has_loop:
            # The tick that a message follows, and the one after it.
            starts = [index for index, (_, byte) in enumerate(cable.heard) if byte == 0x7D]
            count, after = 0, []
            for index, (_, byte) in enumerate(cable.heard):
                count += byte == TICK
                if starts and index == starts[0]:
                    starts.pop(0)
                    after.append(late[min(count, len(late) - 1)])
            print(f"    the {len(after)} ticks right after a message: {describe(after)}")


def steady(cable, conductor, bars):
    begin = len(conductor.state.get("changes", []))
    waited = conductor.start(120)
    conductor.wait_for_bar(bars // 3)
    conductor.send(do="change", beatsPerMinute=131.5, beats=4, unit=4)
    conductor.wait_for_bar(2 * bars // 3)
    conductor.send(do="change", beatsPerMinute=180, beats=6, unit=8)
    conductor.wait_for_bar(bars)
    conductor.send(do="stop")
    conductor.wait(lambda state: state["state"] == "stopped")
    assert "reason" not in conductor.state, conductor.state
    time.sleep(0.1)
    ticks = cable.times(TICK)
    late = lateness(cable, conductor, begin)
    stop = cable.times(STOP)
    assert len(stop) == 1 and stop[0] > ticks[-1], "want one Stop at the end"
    assert len(cable.times(START)) == 1, "want one Start"
    print(
        f"{len(ticks)} ticks in {bars + 1} bars, the first line {waited:.0f} ms after the start. "
        f"After their frame, in ms: {describe(late)}"
    )
    assert min(late) > -0.5 and statistics.median(late) < 1, "want each tick close to its frame"


def broken(cable, conductor, command):
    begin = len(conductor.state.get("changes", []))
    conductor.start(120)
    conductor.wait_for_bar(2)
    time.sleep(0.6)
    subprocess.run(command, check=True, stdout=subprocess.DEVNULL)
    conductor.wait_for_bar(8)
    changes = conductor.state["changes"][begin:]
    conductor.send(do="stop")
    conductor.wait(lambda state: state["state"] == "stopped")
    assert "reason" not in conductor.state, conductor.state
    time.sleep(0.1)
    ticks = cable.times(TICK)
    # A tick has 1/48 of a second here. The frames of the card aren't compared.
    late = [(at - ticks[0]) / 1e6 - tick * 1e3 / 48 for tick, at in enumerate(ticks)]
    marks = [(change["bar"], change["beat"]) for change in changes if change.get("newClock")]
    print(
        f"{len(ticks)} ticks, the new clock at (bar, beat) {marks}. "
        f"Off by time, in ms: least {min(late):.3f}, median {statistics.median(late):.3f}, most {max(late):.3f}"
    )
    assert len(ticks) == 9 * 96, "want each tick once"
    assert max(map(abs, late)) < 8, "want each tick at its time"


def fault(cable, conductor, command, reason):
    conductor.start(120)
    conductor.wait_for_bar(1)
    time.sleep(0.6)
    subprocess.run(command, check=True, stdout=subprocess.DEVNULL)
    conductor.wait(lambda state: state["state"] == "stopped")
    time.sleep(0.1)
    assert conductor.state["reason"] == reason, conductor.state
    assert conductor.state["changes"][-1].get("end"), conductor.state["changes"]
    assert cable.heard[-1][1] == STOP, "want a Stop at the end"
    gap = (cable.times(STOP)[-1] - cable.times(TICK)[-1]) / 1e6
    print(f"{reason}: {conductor.state['message']}. Stop came {gap:.0f} ms after the last tick")


def main():
    directory, what, *rest = sys.argv[1:]
    cable = Cable(f"{directory}/clock")
    conductor = Conductor(f"{directory}/clock.sock")
    if what == "steady":
        steady(cable, conductor, int(rest[0]))
    elif what == "chords":
        chords(cable, conductor, float(rest[0]), float(rest[1]))
    elif what == "broken":
        broken(cable, conductor, rest)
    else:
        fault(cable, conductor, rest, {"ending": "Ending", "gone": "SinkLost"}[what])


main()
