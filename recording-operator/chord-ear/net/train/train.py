# /// script
# requires-python = ">=3.12"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1", "torch==2.16.0"]
# ///
"""Trains the net that names chords, on the songs that music.py makes. It never sees a record.

    uv run train.py songs work --count 2000 --jobs 5      makes the songs' frames, with labels
    uv run train.py learn work --minutes 60 --threads 6   trains, and keeps what it has so far
    uv run train.py write work own.npz                    writes the weights for `pack`

Each step can be stopped and started again. The songs are the same each time. The weights
aren't, to the last digit: how many steps fit into the minutes depends on the machine.

The layers are small convolutions over time and pitch, then an LSTM in both directions, and a
probability for each of 24 chords. The finder computes the same frames and layers in Rust; see
src/net/octaves.rs and src/net/ of the crate chord-ear.
"""

import argparse
import math
import os
import time
from multiprocessing import Pool
from pathlib import Path

import numpy as np
import torch
import torch.nn.functional as F
from torch import nn

import music

HOP = 1024
FRAMES_PER_SECOND = music.RATE / HOP

# The pitches of a frame: seven octaves from the C at 32.7 Hz, in thirds of a semitone.
LOWEST = 32.70319566257483
OCTAVES = 7
PER_OCTAVE = 36
PER_SEMITONE = 3
PITCHES = OCTAVES * PER_OCTAVE

# What a frame's label is, besides 0 to 11 for major and 12 to 23 for minor.
UNKNOWN = -1
NO_CHORD = 24

SEED = 0
KEPT_BACK = 40  # songs that only measure
BATCH = 24
EXCERPT = 215  # frames, about 10 seconds


# ---------------------------------------------------------------------------------------------
# Frames


def octave_filters():
    """A filter for each pitch of the highest octave: a Hann window of as many waves as it takes
    to tell the pitch from its neighbor. The octaves below use the same ones at a lower rate."""
    waves = 1 / (2 ** (1 / PER_OCTAVE) - 1)
    filters = []
    for step in range(PER_OCTAVE):
        pitch = LOWEST * 2 ** (OCTAVES - 1 + step / PER_OCTAVE)
        length = waves * music.RATE / pitch
        half = int(length // 2)
        time_ = np.arange(-half, half + 1)
        window = 0.5 + 0.5 * np.cos(2 * np.pi * time_ / length)
        wave = np.exp(-2j * np.pi * pitch / music.RATE * time_)
        filters.append(window / window.sum() * wave * np.sqrt(length))
    return filters


def halving_filter():
    """What the sound goes through before every second sample is dropped."""
    time_ = np.arange(-31, 32)
    taps = np.sinc(2 * 0.22 * time_) * (0.5 + 0.5 * np.cos(np.pi * time_ / 32))
    return taps / taps.sum()


def frames_of(sound):
    """How loud each pitch is in each frame. The middle of frame i is at sample i * HOP."""
    count = len(sound) // HOP + 1
    frames = np.zeros((count, PITCHES), np.float32)
    filters = octave_filters()
    halving = halving_filter()
    hop = HOP
    sound = sound.astype(np.float64)
    margin = 600
    for octave in range(OCTAVES):
        padded = np.pad(sound, (margin, margin + hop))
        middles = margin + hop * np.arange(count)
        first = (OCTAVES - 1 - octave) * PER_OCTAVE
        for step, taps in enumerate(filters):
            half = len(taps) // 2
            windows = np.lib.stride_tricks.sliding_window_view(padded, len(taps))
            frames[:, first + step] = np.abs(windows[middles - half] @ taps) * 2 ** (octave / 2)
        sound = np.convolve(sound, halving, "same")[::2]
        hop //= 2
    return frames


def retuned(frames, semitones):
    """Moves the pitches of a band that's out of tune to where 440 Hz would have them."""
    shift = semitones * PER_SEMITONE
    whole = int(np.floor(shift))
    rest = np.float32(shift - whole)
    lower = np.clip(np.arange(PITCHES) + whole, 0, PITCHES - 1)
    upper = np.minimum(lower + 1, PITCHES - 1)
    return frames[:, lower] * (1 - rest) + frames[:, upper] * rest


def scaled(frames):
    """What the net gets. The frames come in with a deviation of 1 over the last 20 seconds (here:
    over the song), so that it doesn't matter how loud a record is."""
    return torch.log1p(3 * frames)


def make_song(job):
    number, directory = job
    path = directory / f"{number}.npz"
    if path.exists():
        return
    sound, labels, detuned = music.song(number)
    # The finder hears the tuning only roughly, so the net gets it roughly.
    heard = detuned + np.random.default_rng(number).normal(0, 0.03)
    frames = retuned(frames_of(sound), heard)
    frames /= frames.std() + 1e-9
    seconds = np.arange(len(frames)) / FRAMES_PER_SECOND
    chords = np.full(len(frames), UNKNOWN, np.int64)
    for label in labels:
        name = NO_CHORD if label.root is None else label.root + 12 * label.minor
        chords[(seconds >= label.start) & (seconds < label.end)] = name
    unfinished = path.with_suffix(".unfinished.npz")
    np.savez(unfinished, frames=frames.astype(np.float16), chords=chords)
    os.replace(unfinished, path)


def make_songs(directory, count, jobs):
    directory.mkdir(parents=True, exist_ok=True)
    with Pool(jobs) as pool:
        for _ in pool.imap_unordered(make_song, [(n, directory) for n in range(count)]):
            pass


def read_songs(directory, count):
    frames, chords = [], []
    for number in range(count):
        with np.load(directory / f"{number}.npz") as song:
            frames.append(song["frames"])
            chords.append(song["chords"])
    return torch.tensor(np.stack(frames)), torch.tensor(np.stack(chords))


# ---------------------------------------------------------------------------------------------
# The net


class Net(nn.Module):
    # The name of each convolution, its channels, and how many pitches it adds at the edges.
    LAYERS = (
        ("1a", 8, 1),
        ("1b", 8, 1),
        ("1c", 8, 1),
        ("2a", 16, 1),
        ("2b", 16, 1),
        ("2c", 16, 1),
        ("3a", 32, 1),
        ("3b", 32, 1),
        ("4a", 40, 0),
        ("4b", 40, 0),
    )
    # After these, only the loudest of so many neighboring pitches goes on.
    POOLED = {"1c": 3, "2c": 3, "3b": 4}

    def __init__(self):
        super().__init__()
        self.convolutions = nn.ModuleDict()
        self.norms = nn.ModuleDict()
        channels = 1
        for name, wanted, edge in self.LAYERS:
            self.convolutions[name] = nn.Conv2d(channels, wanted, 3, padding=(1, edge))
            self.norms[name] = nn.BatchNorm2d(wanted)
            channels = wanted
        self.dropout = nn.Dropout(0.3)
        self.lstm = nn.LSTM(3 * channels, 64, bidirectional=True, batch_first=True)
        self.last = nn.Linear(128, 24)

    def forward(self, frames):
        sound = frames[:, None]
        for name, _, _ in self.LAYERS:
            sound = F.selu(self.norms[name](self.convolutions[name](sound)))
            if name in self.POOLED:
                sound = F.max_pool2d(sound, (1, self.POOLED[name]))
        moments = self.dropout(sound.transpose(1, 2).flatten(2))
        return self.last(self.dropout(self.lstm(moments)[0]))


# ---------------------------------------------------------------------------------------------
# Training


def excerpts(frames, chords):
    """A batch: ten seconds of songs, each moved to another key."""
    songs = torch.randint(KEPT_BACK, len(frames), (BATCH,))
    starts = torch.randint(0, frames.shape[1] - EXCERPT, (BATCH,))
    heard, wanted = [], []
    for song, start in zip(songs, starts, strict=True):
        excerpt = frames[song, start : start + EXCERPT].float()
        names = chords[song, start : start + EXCERPT]
        steps = int(torch.randint(-5, 7, (1,)))
        heard.append(transposed(excerpt, steps))
        moved = (names % 12 + steps) % 12 + 12 * (names // 12)
        wanted.append(torch.where(named(names), moved, names))
    return torch.stack(heard), torch.stack(wanted)


def named(chords):
    return (chords >= 0) & (chords < NO_CHORD)


def transposed(frames, steps):
    """Moves all pitches by semitones. What comes in from outside is silent."""
    pitches = PER_SEMITONE * steps
    moved = torch.roll(frames, pitches, 1)
    if pitches > 0:
        moved[:, :pitches] = 0
    elif pitches < 0:
        moved[:, pitches:] = 0
    return moved


def roughened(frames):
    """What differs from record to record: how loud, how bright, how noisy, and pitches that
    are missing."""
    loudness = torch.exp(0.25 * torch.randn(BATCH, 1, 1))
    slope = torch.linspace(-1, 1, PITCHES) * 0.6 * torch.randn(BATCH, 1, 1)
    frames = frames * loudness * torch.exp(slope)
    frames = torch.relu(frames + 0.15 * torch.rand(BATCH, 1, 1) * torch.randn_like(frames))
    return frames * (torch.rand(BATCH, 1, PITCHES) > 0.03)


def measured(net, frames, chords):
    """How often the root, and the root and the third, are right in the songs that were kept back.
    And how likely the likeliest root is on average where there's no chord: at best, 1 in 12."""
    net.eval()
    with torch.no_grad():
        chances = torch.cat([net(scaled(part.float())).softmax(-1) for part in frames.split(10)])
    net.train()
    said = chances.argmax(-1)
    known = named(chords)
    root = (said % 12 == chords % 12)[known].float().mean()
    name = (said == chords)[known].float().mean()
    roots = chances[..., :12] + chances[..., 12:]
    false = roots.amax(-1)[chords == NO_CHORD].mean()
    return float(root), float(name), float(false)


def wrongness(said, wanted, weights):
    """The loss. Where there's no chord, the net has to call all 24 equally likely: that says
    nothing, and leaves the finder to its arithmetic."""
    said, wanted = said.flatten(0, 1), wanted.flatten()
    chord, none = named(wanted), wanted == NO_CHORD
    names = F.cross_entropy(said[chord], wanted[chord], weight=weights, label_smoothing=0.05)
    if not none.any():
        return names
    even = -F.log_softmax(said[none], -1).mean()
    share = none.sum() / (none.sum() + chord.sum())
    return (1 - share) * names + share * even


def learn(directory, minutes, threads):
    torch.manual_seed(SEED)
    torch.set_num_threads(threads)
    count = len([path for path in directory.glob("*.npz") if path.stem.isdigit()])
    frames, chords = read_songs(directory, count)
    net = Net()
    optimizer = torch.optim.AdamW(net.parameters(), 2e-3, weight_decay=1e-2)
    # There are fewer minor chords than major ones, so each counts a little more.
    weights = torch.ones(24)
    weights[12:] = 1.3
    checkpoint = directory / "net.pt"
    state = {"step": 0, "spent": 0.0}
    if checkpoint.exists():
        state = torch.load(checkpoint, weights_only=True)
        net.load_state_dict(state["net"])
        optimizer.load_state_dict(state["optimizer"])
        torch.manual_seed(SEED + state["step"])
    print(f"{count} songs, {sum(p.numel() for p in net.parameters())} weights", flush=True)
    step, spent, losses = state["step"], state["spent"], []
    while spent < 60 * minutes:
        began = time.monotonic()
        rate = 2e-3 * min(1, (step + 1) / 200) * (0.5 + 0.5 * math.cos(math.pi * spent / (60 * minutes)))
        for group in optimizer.param_groups:
            group["lr"] = rate + 1e-5
        heard, wanted = excerpts(frames, chords)
        loss = wrongness(net(scaled(roughened(heard))), wanted, weights)
        optimizer.zero_grad()
        loss.backward()
        nn.utils.clip_grad_norm_(net.parameters(), 1)
        optimizer.step()
        losses.append(loss.item())
        step += 1
        spent += time.monotonic() - began
        if step % 200 == 0:
            root, name, false = measured(net, frames[:KEPT_BACK], chords[:KEPT_BACK])
            print(
                f"{spent / 60:5.1f} min, step {step}: loss {np.mean(losses):.3f}, root {root:.3f}, "
                f"name {name:.3f}, without a chord {false:.2f}",
                flush=True,
            )
            losses = []
            keep(checkpoint, net, optimizer, step, spent)
    keep(checkpoint, net, optimizer, step, spent)


def keep(checkpoint, net, optimizer, step, spent):
    unfinished = checkpoint.with_suffix(".unfinished")
    torch.save(
        {"net": net.state_dict(), "optimizer": optimizer.state_dict(), "step": step, "spent": spent},
        unfinished,
    )
    os.replace(unfinished, checkpoint)


# ---------------------------------------------------------------------------------------------
# The file for the finder


def write(directory, path):
    """Writes the weights with the names that `pack` wants. In use, a batch norm only multiplies
    and adds, so it becomes a part of the convolution before it."""
    net = Net()
    net.load_state_dict(torch.load(directory / "net.pt", weights_only=True)["net"])
    arrays = {}
    with torch.no_grad():
        for name, convolution in net.convolutions.items():
            norm = net.norms[name]
            scale = norm.weight / torch.sqrt(norm.running_var + norm.eps)
            layer = f"audio_feature_block.conv{name}"
            arrays[f"{layer}.weight"] = convolution.weight * scale[:, None, None, None]
            arrays[f"{layer}.bias"] = (convolution.bias - norm.running_mean) * scale + norm.bias
        for name, values in net.lstm.state_dict().items():
            arrays[f"lstm1.{name}"] = values
        arrays["final_fc1.weight"] = net.last.weight
        arrays["final_fc1.bias"] = net.last.bias
    np.savez(path, **{name: values.detach().numpy().astype("<f2") for name, values in arrays.items()})


def main():
    parser = argparse.ArgumentParser(description="Trains the net that names chords.")
    steps = parser.add_subparsers(dest="step", required=True)
    songs = steps.add_parser("songs", help="make the songs' frames")
    songs.add_argument("work", type=Path)
    songs.add_argument("--count", type=int, default=2000)
    songs.add_argument("--jobs", type=int, default=4)
    learning = steps.add_parser("learn", help="train the net")
    learning.add_argument("work", type=Path)
    learning.add_argument("--minutes", type=float, default=60)
    learning.add_argument("--threads", type=int, default=4)
    writing = steps.add_parser("write", help="write the weights for pack")
    writing.add_argument("work", type=Path)
    writing.add_argument("file", type=Path)
    arguments = parser.parse_args()
    if arguments.step == "songs":
        make_songs(arguments.work, arguments.count, arguments.jobs)
    elif arguments.step == "learn":
        learn(arguments.work, arguments.minutes, arguments.threads)
    else:
        write(arguments.work, arguments.file)


if __name__ == "__main__":
    main()
