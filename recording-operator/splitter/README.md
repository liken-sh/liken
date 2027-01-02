# `splitter`

`splitter` takes parts, such as the vocals or the guitar, out of a song while
it plays. The song comes in on the channels of a mixer that a phone is
connected to, and goes back to other channels of the same mixer some seconds
later, without the parts that are out. A second output has the whole song and
every part for a recorder.

`recording-operator` runs it in a pod with a claim for the mixer's `Sink`.
`control` reads its state for the screen, and says which parts are out and
whether people hear the phone itself. The
files in `testdata/` are examples of everything that passes between them, and
the tests here and the operator's use the same ones.

## The command

`splitter run` runs until `SIGTERM`.

| Flag | What it is | Default |
| --- | --- | --- |
| `--source-node NAME` | The PipeWire node of the `Source` that has the song | Required |
| `--in CHANNELS` | The one or two channels of the `Source` with the song, such as `17,18` | Required |
| `--return CHANNELS` | The one or two channels of the `Sink` that the song goes back on, such as `15,16` | Required |
| `--model PATH` | The directory of the model | `/model` |
| `--port NUMBER` | The port of the HTTP server | `8080` |
| `--threads NUMBER` | How many threads split the song | `5` |
| `--silence DBFS` | Below this level, no song plays, from -100 to -20 | `-60` |

The channels count from 1, as on the mixer, with the left one first. One
channel of the `Source` becomes both sides of the song. One channel of the
`Sink` gets the mean of both sides.

An input is never quite silent, because a phone and a preamp have some noise.
`--silence` has to be above that noise. If it isn't, the state stays `playing`
after the song, the model runs all the time, and the delay never gets shorter.

`PIPEWIRE_NODE` has the name of the `Sink`'s node, and `PIPEWIRE_REMOTE` the path
of PipeWire's socket. The claim for the `Sink` sets both.

| Exit status | Meaning |
| --- | --- |
| 0 | The splitter was stopped |
| 1 | A failure that another run can fix |
| 2 | The command line or the environment is wrong |

A missing model, a missing node, or a PipeWire that isn't running doesn't end
the program. It says so in its state, and tries again. It reads `model.json`
only at its start. When a thread crashes, the whole program ends with `SIGABRT`,
so that the kubelet starts it again.

## The song's way through PipeWire

The splitter has three streams:

- **The song** comes from all channels of the `Source`, and the splitter uses the
  ones of `--in`.
- **What a player hears** goes to all channels of the `Sink`. The ones that
  `--return` doesn't name get silence.
- **`liken.play-along`** is a node of its own, an `Audio/Source` that a recorder
  can capture like a mixer's. Its channels have no positions. They are the left
  and the right side of the whole song, and then the left and the right side of
  each part in the model's order. The model in the example has six parts, so
  the node has 14 channels. Nothing is taken out of them.

`liken.play-along` has each sound at the instant when the `Sink` plays it, by
the clock of the `Source`. So a recording of the node and a recording of the
mixer line up. A client that captures the node sets `node.dont-reconnect`, as
the recorder does. Without it, WirePlumber moves the client to a new default
source when `liken.play-along` was the only source at the start. The splitter
measures that instant to within 3 ms, once it has played for 32 of the `Sink`'s
cycles. The node runs all the time and has silence when no song plays, so a
recorder never loses its links. It has the priority -1, so WirePlumber doesn't
choose it as a default source over a sound card.

The stream from the `Source` and `liken.play-along` are in one `node.group`, so the
`Source` drives both. The stream to the `Sink` is in no group. If it were in the
same one, PipeWire would give the `Source` and the `Sink` one driver, and the
recorder of a session would get a gap each time the splitter starts or ends.

WirePlumber links the streams, and the splitter checks every link by the number
of its ports. It opens another stream when a link is gone.

## Steps and the delay

The model hears a window of music, 7.8 seconds in the example, and splits a
piece of it. A piece is 3 seconds long, and the window goes on for 1 second
after it, because a model is worse at the ends of what it hears. Each piece
fades into the next one for 50 ms.

What a player hears is the song minus the parts that are out. With nothing out,
it's the song itself, sample for sample. The sum never goes above full scale. A part fades out or back in within
50 ms, about 80 ms after the request.

The song goes out as late as the steps need: the piece, the second after it, the
time that a step takes, and 0.4 seconds to spare. A step of 2 seconds makes that
about 6.5 seconds. The splitter measures the time of a step when it loads the
model, and then on every step.

- When a step is too slow, the song fades out for 50 ms, waits until the next
  piece is ready, and fades in where it stopped. The next step takes everything that arrived in the
  meantime, up to 4 seconds, so the machine can catch up.
- The delay gets shorter again in the next silence of the song that lasts 2
  seconds.
- When more than 20 seconds wait, the splitter skips them. It also drops the old
  song when nothing came from the `Source` for more than a second.
- One very slow step doesn't hold up the next songs. For the delay, a step counts
  4 seconds at most, because a machine that needs longer can't keep up anyway.
- While a whole piece is below `--silence`, the model doesn't run.

With the example's model, the splitter needs about 1.1 GB of memory, and with a
graph that isn't folded, 2.2 GB. Only the threads that split have a lower
priority, `nice` 10, so on a busy machine the sound and a recorder come first.

The log has a line each time the sound to the `Sink` stopped or jumped because a
thread was late. One at the end is normal when the `Source` goes away.

## `GET /state`

A stream of JSON lines that lasts until the client leaves or the splitter ends.
A line comes at most every 50 ms while there is sound, and once a second in
silence. [`testdata/state.jsonl`](testdata/state.jsonl) has an example of each
state.

| Field | What it is |
| --- | --- |
| `now` | `CLOCK_MONOTONIC` in milliseconds, the clock that the recorder's streams have |
| `state` | One of the states below |
| `message` | What is wrong or what the splitter waits for. Missing when there's nothing to say |
| `delay` | How many seconds after the phone the player hears the song. In `starting`, it's the delay that the splitter expects. `null` in every state but `starting` and `playing` |
| `model` | The `name` in `model.json`, or `null` when the splitter can't read that file |
| `parts[]` | The parts in the model's order, with `name`, `key`, `peak`, and whether the part is `out`. Empty when `model` is `null` |
| `song` | The peaks of the whole song, `left` and `right`. In `direct`, those of what arrives from the phone |
| `heard` | The same for what the player hears |

A peak is the highest sample since the line before, in dBFS. It's `null` below
-80 dBFS, whatever `--silence` is. It belongs to the sound that goes out now, and not to the one that
arrives, except in `direct`, where the two have no delay between them. A client that
reads slowly misses lines, and the next line then has the highest peaks of all that it
missed since the last change to or from `direct`. The `peak` of a part is how loud it is in
the song, also while it's out.

| State | Meaning |
| --- | --- |
| `loading` | The model isn't ready, so nothing goes out |
| `direct` | People hear the phone itself, and the splitter rests. See [`PUT /direct`](#put-direct) |
| `silent` | No song plays, or it's below `--silence` |
| `starting` | A song plays on the phone, and the player doesn't hear it yet |
| `playing` | The player hears the song |
| `late` | A step was too slow, and the song waits |
| `failed` | The splitter can't work, and `message` says why. It keeps trying, except when `model.json` is wrong |

## `PUT /without`

The body is a JSON array with the names of the parts that are out, as in
[`testdata/without.json`](testdata/without.json). It replaces the one before, so
`[]` brings every part back.

| Status | Meaning |
| --- | --- |
| 204 | Done |
| 400 | The body isn't an array of names, or one of them isn't a part of the model. Nothing changes, and the text says what is wrong |
| 503 | The splitter can't read `model.json`, so it knows no parts |

The splitter doesn't store the choice. After its start it plays nothing until
the first `PUT`, or for 10 seconds, so that a restart doesn't let a voice
through that was out. A client therefore has to send the choice again after each
new connection to the splitter.

## `PUT /direct`

The body is the JSON `true` or `false`. With `true`, people hear the phone itself on
the mixer, without the delay, so the splitter rests: it plays nothing, and the
model doesn't run. The song fades out within 50 ms, about 80 ms after the request.
The state is then `direct`, and `delay`, `heard`, and the `peak` of every part are
`null`. `song` has the peaks of what arrives from the phone, so a client still knows
that a song plays. `loading` and `failed` come before `direct`, and `song` is `null`
in them.

With `false`, the splitter splits what arrives from that moment on, as it does with a
song that just began. So the state is `starting`, or `silent` without a song, and the
song goes on after the delay, where it was when the request came. Nothing of it is
lost or played twice. The model also hears the seconds before the request, as before
any other piece, and nobody else does.

| Status | Meaning |
| --- | --- |
| 204 | Done, also when the splitter was in this mode already. That changes nothing |
| 400 | The body isn't `true` or `false`. Nothing changes, and the text says what is wrong |

The request works in every state, also while the model loads. The splitter doesn't
store the mode, and starts with `false`. A client therefore sends it again
after each new connection, and before `PUT /without`, because the splitter plays
nothing until that request or for 10 seconds.

## The model

The splitter has no model of its own. `--model` is a directory with `model.json`
and the weights, which `recording-operator` mounts from an image that has only
these files and their licenses. [`testdata/model.json`](testdata/model.json) is an
example:

| Field | What it is |
| --- | --- |
| `name` | The name in the state |
| `format` | `onnx` |
| `file` | The file with the weights, beside `model.json` |
| `sampleRate` | The rate of the model in Hz. The splitter converts the song |
| `window` | How many samples of each channel the model takes, 6 to 60 seconds |
| `parts[].name` | A DNS label of at most 50 characters |
| `parts[].key` | The key that takes the part out, one letter from a to z |

The model's one input is `(1, 2, window)` 32-bit floats: the left channel and then
the right one, between -1 and 1. Its one output is `(1, parts, 2, window)`, with
the parts in the order of `parts`. The splitter subtracts parts from the song, so
the parts have to line up with the input, sample for sample, and have its level.

Fold the constants of the graph before you package a model. An exporter can write
thousands of small operations on constants, and OpenVINO, which runs the model,
folds them one at a time. HT Demucs as published took it more than 5 minutes to
load, at each start of the pod. After one pass of ONNX Runtime's basic optimizer,
it took 5 seconds, and the parts of a song were the same to a millionth of full
scale:

```python
import onnxruntime

options = onnxruntime.SessionOptions()
options.graph_optimization_level = onnxruntime.GraphOptimizationLevel.ORT_ENABLE_BASIC
options.optimized_model_filepath = "folded.onnx"
onnxruntime.InferenceSession("model.onnx", options, providers=["CPUExecutionProvider"])
```

Use the basic level. The higher ones write operations that only ONNX Runtime
has. The state is `loading` for as long as a load takes, and the splitter answers
requests during it.

## Checks

`make test` runs the format check, `clippy`, and the tests with their coverage
floor. The tests need no PipeWire, no OpenVINO, and no model: a fake whose parts
are fixed shares of the song stands in for the model.

No test covers `src/client.rs`, `src/engine.rs`, or the PipeWire client in
`../playback`, which the recorder's player uses too. After a change to one of them
or to the image, run the smoke check by hand. It plays 40 seconds of noise
through the splitter in a PipeWire of its own, with a model whose parts are known
shares of the song, and compares every sample. Then it kills the splitter four
times while the recorder records the same `Source`, and checks that the recording
has no gap. It can't reach a sound card. The image `recorder-smoke` has `pw-cat`,
which plays and records the noise:

```sh
docker buildx bake recording-operator-splitter recording-operator-recorder audio-operator --load
docker buildx bake recording-operator-recorder --load \
  --set recording-operator-recorder.target=smoke \
  --set recording-operator-recorder.tags=recorder-smoke
recording-operator/splitter/smoke/run.sh <splitter image> <recorder image> recorder-smoke <audio-operator image>
```
