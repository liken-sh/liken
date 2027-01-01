# `recorder chords` and `recorder name-chords`

`recorder chords` hears inputs of a studio, and says for each one which chord sounds and which
one is next. An input is one or more channels of a `Source` that have one sound, such as both
sides of a phone. `recorder name-chords` writes the chords of an archived session into a file
beside its tracks.

The arithmetic is in the crate [`../chord-ear`](../chord-ear/), and so is a small neural net
that helps it. [`../chord-ear/net/README.md`](../chord-ear/net/README.md) says how to bring
another net.

The files `testdata/chords-*` and `testdata/name-chords-*` are examples of everything that
passes between the operator and these programs.

## `recorder chords`

It runs until `SIGTERM`. It takes the sound from PipeWire, and only while somebody reads the
state, and for 30 seconds after that. So `control` can restart, and finds the song as it was. It
saves nothing.

| Flag | What it is |
| --- | --- |
| `--source NAME` | The name of the `Source`. Required |
| `--source-node NAME` | The name of its node in PipeWire. Required |
| `--input NAME=NUMBERS` | An input with its channels of the `Source`, from 1, such as `phone=17,18`. Required, and can come again |
| `--splitter NAME` | An `--input` before it that people hear through the splitter. Can come again |
| `--model PATH` | The directory of another net. When it can't be used, the program takes its own |
| `--outbox PATH` | Where the outbox of a `Recorder` with `spec.layers` is mounted, for `GET /chords` |
| `--port NUMBER` | The port. The default is 8080 |

`PIPEWIRE_REMOTE` has the path of PipeWire's socket. `PIPEWIRE_NODE` names the `Sink` of the
claim, and the program ignores it.

| Exit status | Meaning |
| --- | --- |
| 0 | It was stopped |
| 1 | The port can't be opened |
| 2 | The command line is wrong |

A mixer that is off, or a PipeWire that is gone, ends the song of each input, and not the
program.

| Path | What it is |
| --- | --- |
| `GET /state` | The chords now, a stream of lines |
| `GET /model` | The net, a stream with a line each second |
| `GET /chords` | The chords of a take |
| `GET /healthz` | 200, or 503 when the program has worked on one block of sound for 10 seconds |

### `GET /state`

A line comes at each change, and at least once a second:

```json
{"time":1798671600000000000,"inputs":[
  {"name":"phone","beat":500000000,
   "now":{"name":"Am","from":1798671598200000000,"sure":true},
   "next":{"name":"F","at":1798671600200000000,"sure":true},
   "heard":[{"name":"G","from":1798671596200000000,"to":1798671598200000000,"sure":true}]},
  {"name":"guitar","beat":0,"strikes":[1798671592100000000,1798671599850000000]}]}
```

| Field | What it is |
| --- | --- |
| `time` | When the line was sent, so that a reader on another machine can translate the other times |
| `inputs[]` | Every input, in the order of the arguments |
| `inputs[].beat` | The length of a beat, and 0 while nobody knows it |
| `inputs[].now` | The chord that sounds. Absent while nothing sounds, and while nobody knows what people hear |
| `inputs[].next` | The next chord, and when it comes |
| `inputs[].heard[]` | The chords before `now`, the oldest first |
| `inputs[].strikes[]` | When somebody struck strings or keys in the last 10 seconds, the oldest first. Absent when there are none |
| `sure` | Whether the name is right most of the time. A `now` that isn't sure is something that sounds and whose name isn't known. A `next` that isn't sure is a guess |

Every time is in nanoseconds of the machine's clock since 1970, and it's the moment at which a
person hears the sound. PipeWire says when a sample arrived. For an input of `--splitter`,
people hear it some seconds later, and the splitter says how many. The query
`?splitter=ADDRESS:8080` says where its `GET /state` is, as an IP address, and the newest reader
who names one is right. So the next chord of a song from the splitter is a chord that the
program has heard already.

A line with a new strike comes less than 0.1 s after the strike. None comes when an old one leaves
the list, so the list can be up to a second behind then. The time of a strike is right to about 0.04 s, and
can move by a millisecond or two from one line to the next, as `from` can, because the clock of the mixer
isn't the one of the machine.

A chord that rings, hum, and noise are no strikes. Neither is what is more than about 15 dB weaker
than the strongest strikes of the last seconds, such as a metronome that the microphone of a guitar
hears. After a pause, or a minute of soft playing, weaker ones count again. So somebody who
suddenly plays that much softer has no strikes for some seconds. A voice in the same microphone, or a
knock on the guitar, can be a strike. So can the first sound of an input.

When the splitter doesn't answer for 5 seconds, its inputs have no chords any more, unless people
heard the phone itself.

### `GET /model`

```json
{"name":"own-1","failure":"opening model.json: No such file or directory (os error 2)"}
```

`name` is the net that finds the names now, and `failure` why it's not the one of `--model`.

### `GET /chords`

`control` asks for the chords of a take, right after it. The program finds them in the files of
the outbox, which still grow. It answers one question at a time.

| Query | What it is |
| --- | --- |
| `recording` | The uid of the `Recording`, whose directory in the outbox has its name |
| `track` | A track of the take. Can come up to 64 times, and together they are one sound |
| `rate` | The sample rate, from 8000 to 192000 |
| `from`, `frames` | The take, in samples from the start of the files |
| `beat`, `beatFrames`, `beats` | Optional: the first sample of a bar, the length of a beat, and how many beats a bar has. A chord then starts on a beat |

```json
{"chords":[{"name":"Am","from":0,"frames":96000},{"from":96000,"frames":48000}]}
```

A chord without a `name` is something that sounds and whose name isn't known.

| Status | When |
| --- | --- |
| 400 | The query is wrong |
| 404 | The program has no outbox, or the outbox doesn't have the session or the track. A file that is no track, a named pipe, and a directory count as missing |
| 503 | The file doesn't have all of the take yet, or can't be read. A name that leads out of the outbox gets this too |
| 500 | A bug ended the work on this take, and the log has it. The chords of the live view go on, and `control` doesn't ask about the take again |

## `recorder name-chords`

It writes `chords.yaml` beside `session.yaml` in the archive. The manual of the operator describes
that file. A `chords.yaml` that is there already stays as it is when it has the `uid` of the same
`Recording` and the name of a `model`, also when a person changed it. One with that `uid` and without
a `model` is replaced. One of another `Recording` is a fault, and stays too.

| Flag | What it is |
| --- | --- |
| `--archive PATH` | The root of the archive. The default is `/archive` |
| `--directory NAME` | The directory of the session below it. Required |
| `--uid UID` | The uid of the `Recording`. Another one in `session.yaml` is a fault. Required |
| `--input NAME=TRACKS` | An input with the names of its tracks, such as `piano=piano-left,piano-right`. Required, and can come again |
| `--model PATH` | The directory of another net |
| `--report PATH` | Where the report goes. The default is `/dev/termination-log` |

The report is one line of JSON, also on the standard output:

```json
{"model":"own-1","failed":[{"file":"piano-left.wav","reason":"Missing","message":"the archive has no piano-left.wav"}]}
```

`model` is the net that found the names, and `modelFailure` why it isn't the one of `--model`. The
exit status and the reasons are the ones of `recorder archive`, in [`README.md`](README.md).

## Working on it

`src/chords/finder.rs` is what the program knows, and takes the time as an argument, so its tests
have no threads and no clock. `src/chords/program.rs` has the threads, and
`src/chords/server.rs` the paths. `src/chords/stretch.rs` finds the chords of files, for a take and
for a session.

The first chord finder was a program in Go. `testdata/chords-of-a-session.yaml` is a file that it
wrote, and a test compares all of its bytes.
