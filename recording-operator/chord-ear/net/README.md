# The net of the chord finder

The module `net` of the crate `chord-ear` runs a small neural net that hears chords in a song, for
the chord finder of a `Recorder`. The net is in [`own/`](own/), as a part of the program. It learned only from music
that [the scripts in `train/`](train/) make, so it's under this repository's license.
`spec.chords.model.image` puts another net in its place, from an image that has only files.

It reads the files, turns sound into the frames that the net knows, and says for each tenth of a
second how likely each chord is. `Ear` mixes that with its own arithmetic. All of it is plain
Rust, without a library for neural nets.

## The files of a net

| File | What it is |
|---|---|
| `/model.json` | How to run the weights |
| `/chords.safetensors` | The weights. `model.json` has the name |
| `/NOTICE` | In an image, where the weights came from, and what they learned from |
| `/LICENSE` | In an image, their license |

```json
{ "name": "small-1", "format": "safetensors", "kind": "chords-cqt-1", "file": "chords.safetensors",
  "sampleRate": 22050, "hop": 1024, "norm": "input", "mix": {"arithmetic": 0.2, "net": 0.3} }
```

| Field | Meaning |
|---|---|
| `name` | What the condition `ChordsReady` calls the model |
| `format` | The format of the weights: `safetensors` |
| `kind` | The layers, and what they hear: `chords-cqt-1`, below |
| `file` | The weights, in the same directory |
| `sampleRate` | The sample rate of the sound that the net hears: 22050 Hz |
| `hop` | How many samples lie between two frames: 512 or 1024 |
| `norm` | `layers` when each layer has an instance norm, and `input` when only the frames have a norm. Below |
| `mix` | How much the arithmetic's logarithms and the net's count, where both know something |
| `sounds` | Optional. How likely the likeliest root has to be, from 0 to 1. Below that, no chord sounds, whatever the arithmetic says. For a net that learned to know no root in drums, speech, and noise |
| `sure` | Optional. What has to be true before the screen shows a chord as sure. Below |

A net that is more certain than it's right needs other limits in `sure`. The first five are
likelihoods from 0 to 1:

| Field | A chord is sure when | Usually |
|---|---|---|
| `root` | its root was at least this likely | 0.9 |
| `third` | major or minor was at least this likely. Otherwise the name has no third | 0.92 |
| `lately` | the roots of the last 16 seconds were at least this likely on average | 0.85 |
| `longer` | the roots of the last minute were at least this likely on average | none |
| `next.root`, `next.present`, `next.lately`, `next.longer` | the root of the next chord, the root of the chord that sounds now, the last 16 seconds, and the last minute were at least this likely | `root`, none, `lately`, `longer` |
| `next.heard` | the next chord lasts this many seconds at least, as far as the chord finder has heard | none |
| `next.changes` | at most this many chords a minute began in the last 40 seconds | none |

With `next`, only the limits that are in it count for the next chord, and always one for its root.

## The kind `chords-cqt-1`

A frame has 252 magnitudes, three for each semitone from C1 on, with the tuning of the record
taken out. The filters are as long as 51 periods of a tone, with a Hann window.

| Layer | What it does |
|---|---|
| `conv1a`, `conv1b`, `conv1c` | 3 by 3, up to 16 planes, then the largest of 3 bins |
| `conv2a`, `conv2b`, `conv2c` | 3 by 3, up to 32 planes, then the largest of 3 bins |
| `conv3a`, `conv3b` | 3 by 3, up to 64 planes, then the largest of 4 bins |
| `conv4a`, `conv4b` | 3 by 3 without the bins at the ends, up to 80 planes |
| `lstm1` | An LSTM in both directions, up to 96 cells each |
| `final_fc1` | 24 answers, major and minor from C on. Or 73: no chord, and then major, minor, sus4, sus2, diminished, and augmented |

A SELU follows each convolution. The names and shapes of the arrays are PyTorch's, as float32 or float16. These are the layers
of Junyan Jiang, Ke Chen, Wei Li, and Gus Xia, "Large-Vocabulary Chord Transcription via Chord
Structure Decomposition", ISMIR 2019, whose code is at
<https://github.com/music-x-lab/ISMIR2019-Large-Vocabulary-Chord-Recognition>.

The norms know only the past, because the sound comes as a stream:

- **`layers`:** each plane is measured against its own average and spread in the last 20
  seconds, before the SELU.
- **`input`:** a frame is divided by the spread of all bins in the last 20 seconds. The net gets
  `log(1 + 3x)`. A batch norm has to be folded into the weights of the convolutions.

Once a second, the net answers for the last 9 seconds. A place that has more sound after it gets
a better answer.

## How the net in `own/` was made

[`train/music.py`](train/music.py) makes songs from nothing: guitars, keyboards, a bass, drums,
and a voice, as sums of sines, noise, and loops that ring like a string. It draws the chords at
random. Some songs have passages with only drums, applause, speech, or noise, for which the net
learns that no chord is likelier than another. How often each chord comes is a table that we set
by hand, from what is usual in a key. How each style plays and the range of each sound are set by
hand too. [`train/train.py`](train/train.py) turns the songs into frames and trains the net on
them. No recording, no sample, and no chords that somebody published are in the songs.

We did use 36 real songs, which aren't in this repository, to choose the size of the net and the
numbers in `mix`, `sounds`, and `sure`. The weights learned nothing from them.
[Plan 16](../../plans/16-a-chord-loop-learned-by-ear.md#a-net-that-helps-it) has the marks.

It doesn't know all drums. In 34 made-up tracks of drums alone, a name showed for 5% of the time,
and a sure one for 2%. In the worst of them, a sure name showed for half of the time.

```sh
cd chord-ear/net/train
uv run train.py songs work --count 1440 --jobs 6
uv run train.py learn work --minutes 50 --threads 6
uv run train.py write work own-1.npz
```

- **What it learned from:** 1440 songs of a minute each, so 24 hours. One song in six has
  passages without a chord, which are 11% of all the time. 40 songs were kept back to measure.
- **How long it took:** 50 minutes and 3639 steps, on six threads of a laptop's processor (Intel
  Core Ultra 7 165H) that also did other work, without a GPU.
- **What it knew at the end:** on the 40 songs, 88% of the roots, and 82% with major or minor.

Then `pack`, below, writes the two files. The songs come out the same each time, but the weights
don't, because the training ends after a time and not after a number of steps.

## Make an image

[`pack`](../examples/pack/main.rs) writes the files from a `.npz` of NumPy. It leaves out arrays that the
net doesn't use, and reads the result as the chord finder does. In `chord-ear`:

```sh
cargo run --release --example pack -- -name small-1 -hop 1024 -norm input -arithmetic 0.2 -net 0.3 \
    -license LICENSE -notice NOTICE weights.npz image
```

It wants a license and a notice, because a person who has only the image must be able to tell
where the weights came from. The notice names the source with its commit and digest, what the
net learned from, and what the people who made it say about the license.
[The one of `htdemucs`](../../../htdemucs/data/NOTICE) is an example.

A `Dockerfile` for the directory needs three lines. The weights are a layer of their own, so a
change to a notice downloads no weights again:

```dockerfile
FROM scratch
COPY --chmod=444 image/chords.safetensors /
COPY --chmod=444 image/model.json image/LICENSE image/NOTICE /
```

The net in `own/` comes from the same command, without the two texts. Its numbers are float16,
which halves the file.

## What a file can't do

The files are somebody's, so `Model::read` checks them before anything runs: the size of both files,
the names and shapes, and each number. The largest net has the sizes in the table. A larger one
is refused, because it would take the processor from a recorder. When something is wrong, the
chord finder takes the net in `own/` and says why.

## Tests

The files in [`testdata/net/`](../testdata/net/) come from PyTorch and NumPy, with random weights and made-up sound. The
answers have to agree within a thousandth.
