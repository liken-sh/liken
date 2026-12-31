# `recorder tuner`

`recorder tuner` finds the pitch of what people play into an audio interface, for the screen
of a studio. `recording-operator` runs it in a pod of its own, with a claim for a `Sink` of
the interface. The claim has the socket of PipeWire on that machine, and the tuner takes the
sound of the `Source` there. It has no token for the API server, saves nothing, and keeps
the last quarter of a second in memory.

The files `testdata/tuner-arguments.json` and `testdata/tuner-state.jsonl` are examples of
everything that passes between the operator and this program, and the tests of both sides use
the same ones.

## The command

`recorder tuner` runs until `SIGTERM`.

| Flag | What it is |
| --- | --- |
| `--source NAME` | The name of the `Source`. Each line of the state repeats it. Required |
| `--source-node NAME` | The name of its node in PipeWire. Required |
| `--channel NUMBER=NAME` | A channel of the `Source`, from 1, and its name. Required, and can come again for more channels |
| `--port NUMBER` | The port of `GET /state`. The default is 8080 |

`PIPEWIRE_REMOTE` has the path of PipeWire's socket, and the claim sets it. The claim also
sets `PIPEWIRE_NODE` to the node of the `Sink`, which the tuner ignores.

| Exit status | Meaning |
| --- | --- |
| 0 | It was stopped |
| 1 | The port can't be opened |
| 2 | The command line is wrong |

A mixer that is off, or a PipeWire that is gone, doesn't end the program. It waits for them,
and its state says so.

## `GET /state`

The answer is a stream with one JSON object in each line. The tuner hears the sound only
while at least one client reads the stream, and all of them share it.

| Field | What it is |
| --- | --- |
| `source` | The value of `--source` |
| `state` | `starting`, `listening`, or `failed` |
| `message` | Why it failed. It completes the sentence "The tuner can't hear the mixer, because" |
| `channels[]` | `number` and `name` of every channel, in the order of the arguments |
| `channels[].hertz` | The pitch, when the channel has one |
| `channels[].several` | True when the pitch is the common one of several strings, below all of them. Nobody plays that note |
| `plays` | True while somebody holds a note |

A line comes every 50 ms while a channel has a pitch, also when the pitch stays the same. A
change of `state` comes at once, and without news a line comes each second. A line has no
time in it, because the clocks of two machines can differ. It's about the moment in which it
was sent, and it never has a pitch that is older than 300 ms.

| `message` | When |
| --- | --- |
| `it is away. Turn it on and check its USB cable` | PipeWire has no node with the name, for a second |
| `it has 2 channels, and the Studio names the channel 11` | The node has fewer channels than a `--channel` needs |
| `no sound arrives from it` | The stream is linked, and nothing came for 5 seconds |
| `PipeWire doesn't answer` | PipeWire isn't there, or doesn't link the stream, for 5 seconds |
| `its PipeWire client can't start: `, and an error | The tuner has no thread or no file for it. The next reader starts another one |

## The pitch

[`src/tuner/pitch.rs`](src/tuner/pitch.rs) finds the pitch in the last quarter of a second of
a channel, and [`src/tuner/ear.rs`](src/tuner/ear.rs) decides which channels show one: at
most the three loudest, and no microphone that only hears the instrument next to it.

[`testdata/tuner-sounds.jsonl`](testdata/tuner-sounds.jsonl) has made-up sounds with the
pitches that the first tuner, a program in Go, found in each: strings, voices, trumpets,
drums, noise, chords, and echoes, at 8 to 192 kHz and at levels down to -60 dBFS. The file
has the formula of each sound, and [`src/tuner/sounds.rs`](src/tuner/sounds.rs) makes its
samples. A test compares every pitch, and allows a difference of a millionth of a cent.

## How the graph sees it

The tuner's stream is an asynchronous node of PipeWire's graph (`node.async`). The other
programs of the graph don't wait for it, so one that hangs or has no processor time loses
only its own sound. The sound can reach it one cycle later than a recorder.
`smoke/run.sh` pauses a tuner in the middle of a recording, and compares every sample of
that recording.
