# `recorder play`

`recorder play` plays the layers of a song and a click on the returns of a mixer,
so that somebody can play the next layer over them. It reads the files of
sessions, and writes to none.

`recording-operator` runs it in a pod of its own, with the claim for the mixer's
`Sink`. `control` says what to load, what is heard, and what to play, and reads
the state. The files `testdata/play-*` are examples of everything that passes
between them, and the tests here and the operator's use the same ones.

## The command

`recorder play` runs until `SIGTERM`.

| Flag | What it is | Default |
| --- | --- | --- |
| `--source-node NAME` | The PipeWire node of the `Source` that the takes are recorded from | Required |
| `--return CHANNELS` | The one or two channels of the `Sink` to play on, such as `15,16` | Required |
| `--outbox PATH` | The directory of the outbox, mounted read-only | `/outbox` |
| `--archive PATH` | The directory of the archive, mounted read-only | `/archive` |
| `--port NUMBER` | The port of the HTTP server | `8080` |

The channels count from 1, with the left one first. One channel gets the mean of
both sides. The other channels of the `Sink` get silence.

`PIPEWIRE_NODE` has the name of the `Sink`'s node, and `PIPEWIRE_REMOTE` the path
of PipeWire's socket. The claim for the `Sink` sets both.

| Exit status | Meaning |
| --- | --- |
| 0 | The player was stopped |
| 1 | A failure that another run can fix |
| 2 | The command line or the environment is wrong |

A `Sink` that is gone, or a PipeWire that isn't running, doesn't end the program.
Its state says `failed`, and it tries again.

The stream to the `Sink` is open while a song is loaded, and silent when nothing
plays. PipeWire then drives it all the time, so the player keeps comparing the
two clocks. The stream is in no group with the `Source`. PipeWire would otherwise
give both one driver, and a session that is being recorded would get a gap when the
player starts.

## Places in a song

Every place is a frame of the song at its `sampleRate`, and can be negative.
Frame 0 is the start of the song. `control` rounds every place once, to the
nearest frame, and a half to the even one. The player does the same with the
clicks, so a bar line on the screen is where its click is.

## `PUT /load`

[`testdata/play-load.json`](testdata/play-load.json) is a whole song. It replaces
the one before.

| Field | What it is |
| --- | --- |
| `song` | The uid of the `Song`, or its name while nobody has created it. `control` keeps one value while the song is open |
| `generation` | A number that `control` chooses, such as the `metadata.generation` of the `Song`. The state repeats it |
| `sampleRate` | The rate of the song in Hz |
| `recordings[].uid` | The uid of a session. Its files are in `<outbox>/<uid>/` until the archive has them |
| `recordings[].directory` | Its directory below `--archive`. Absent while the archive doesn't have it, and for an archive that this pod doesn't mount |
| `recordings[].sampleRate` | The rate of its files |
| `recordings[].frames` | How long its files are. For a session that is being recorded, the last `frames` of the recorder's state |
| `layers[].id` | The name of the layer in the other requests |
| `layers[].pieces[]` | What the layer plays, in the order of the song. Empty for a layer that has only a take without an end |
| `pieces[].recording` | One of `recordings[].uid` |
| `pieces[].tracks[]` | The `name` of each file without `.wav`, and how loud it is on the `left` and on the `right` side, from 0 to 1 |
| `pieces[].from`, `pieces[].frames` | The stretch of the files, in their own frames |
| `pieces[].at` | The place of its first frame in the song |

`control` works out the pieces, because the page needs them too. A take over a
stretch of another one gives three pieces: the older take, the new one, and the
older one again. A take with `breaks` gives one for each stretch between them, with
silence where the session lost sound. The player knows nothing about takes. Pieces
of one layer never overlap. A piece fades in for its first 5 ms, and goes on for 5 ms
after its end while it fades out, as far as the files go. So two pieces that meet
cross over.

- The player looks in the outbox first, and in the archive after that. When a
  file goes from one to the other, the player reads on.
- It never reads a frame after `frames`. The recorder is still writing there.
- It reads at least 10 seconds ahead of the place, for each layer.
- A file with another rate is converted. The first frame of a piece is at its
  place all the same.

A load while something plays doesn't stop it. Layers with the same pieces go on,
and the others fade over to the new ones. A load with another `song` stops what
plays.

| Status | Meaning |
| --- | --- |
| 204 | Done. The state says when the files are ready, and which ones are missing |
| 400 | The body isn't a song: a field is missing or unknown, a name would leave its directory, a piece has no `recording`, or two pieces overlap. Nothing changes, and the text says what is wrong |

## `PUT /mix`

What people hear, as in [`testdata/play-mix.jsonl`](testdata/play-mix.jsonl). It
replaces the mix before, and applies within 50 ms.

| Field | What it is |
| --- | --- |
| `layers` | How loud each layer is, by its `id`, from 0 to 1. A layer that isn't named is silent |
| `click` | Absent in a song without a tempo |
| `click.beatsPerMinute` | From 40 to 480. It counts the clicks |
| `click.beats`, `click.unit` | The time signature. The first beat of a bar has a higher click. In 6/8, the fourth one is a little higher too |
| `click.muted` | Whether nobody hears the click. A count-in is heard all the same |

The player halves the sum of the layers, so that several of them have space beside
the click. Above -6 dBFS, it presses the sound together more and more, and nothing
that goes out is above -2.5 dBFS. The click has peaks of about -12 dBFS.

Mute and solo aren't in here. `control` turns them into these numbers, also for the
layer that somebody is playing now. Another tempo moves the clicks that come, and
no layer. The answers are 204 and 400, as for `/load`. A mix before the first load
counts.

## `PUT /play`

[`testdata/play-commands.jsonl`](testdata/play-commands.jsonl) has an example of
each one.

| `do` | What happens |
| --- | --- |
| `listen` | Plays from `from`, until the last layer ends. A song without a sound in it plays its click until `stop` |
| `jump` | Goes on from `from`. It works only while the run `run` is `listening`, so a late one doesn't start anything |
| `take` | Plays from `from`, and goes on after the end of the song until `stop`. Somebody plays from `at` on |
| `stop` | Ends the run `run`. It does nothing when that run is over |

| Field | What it is |
| --- | --- |
| `run` | A name that `control` chooses, and never uses again. The state repeats it. A `listen` or a `take` with the `run` that plays now does nothing, so `control` can send it again |
| `from` | The place at which the run begins |
| `at` | Only for a `take`: where it belongs. `from` is before it by the count-in, or by 4 seconds in a song without a tempo |
| `beatOne` | A place with the first beat of a bar. The clicks count from there, in both directions |
| `silent` | Only for a `take`: the layer that somebody plays again. It is heard until `at`, and not after that |

The click before `at` is the count-in, and nobody can mute it. Without a `click`
in the mix, the time before `at` has no click.

| Status | Meaning |
| --- | --- |
| 204 | Done, or on its way. Only the state says that something plays |
| 400 | The body isn't a command |
| 409 | Not now: nothing is loaded, or a `jump` or a `listen` comes during a take |
| 503 | The `Sink` is gone |

A run waits for its files for up to 2 seconds. After that it begins with the
layers that are ready. The others come in when they are.

`take` doesn't record anything. The session's own recorder does that all the time,
and `control` finds the take in its files afterwards.

## `GET /state`

A stream of JSON lines that lasts until the client leaves or the player ends. A
line comes at once with each change, every 50 ms while something plays, and
once a second otherwise. [`testdata/play-state.jsonl`](testdata/play-state.jsonl)
has an example of each state.

| Field | What it is |
| --- | --- |
| `now` | `CLOCK_MONOTONIC` in milliseconds, the clock that the recorder's streams have |
| `state` | One of the states below |
| `message` | What is wrong, as a sentence for the screen. Only with `failed` |
| `song`, `generation` | The song that is loaded. Absent with `idle` |
| `missing[]` | Each `layer` that can't play all of its pieces, and a `message` that says why |
| `run` | The run that plays, or the last one |
| `at` | The place that goes out at `now`. After a run, the place at which it ended |
| `anchors[]` | Where the run is on the clock of the inputs. See below |
| `dropouts[]` | What nobody heard in this run: the places `from` and `to`, a `cause`, and the `layer`. Without a `layer`, it is everything |

`run`, `at`, `anchors`, and `dropouts` stay until the next run begins, also through a
load. They have everything about the run and not only what is new. So a client that
reads slowly or connects again has missed nothing. At most the last 32 dropouts
are there.

| State | Meaning |
| --- | --- |
| `idle` | Nothing is loaded |
| `loading` | The files aren't ready, or a run waits for its files |
| `ready` | The song can play |
| `listening` | It plays |
| `countIn` | A take runs, and `at` is before its place. The click counts |
| `leadIn` | The same without a tempo |
| `taking` | A take runs, and somebody plays |
| `stopped` | The run is over. After another load, the state is `ready` again |
| `failed` | The player can't play, and `message` says why. It keeps trying |

| `cause` | What happened |
| --- | --- |
| `fileLate` | The disk or the share was too slow. The layer is silent and comes in again at its right place |
| `fileMissing` | The file or this stretch of it isn't there |
| `underrun` | The sound to the `Sink` stopped for a moment |
| `clockChanged` | PipeWire has another clock or another length of its cycles |

After a new connection, `control` sends the load and the mix again, and never a
command. When the player ended during a take, the session still has the take.
Its place is then the one of the last line that `control` read.

## Where a take belongs

The return and the inputs are two sides of one card, and run at one speed.
PipeWire counts each from a start of its own. An entry of `anchors` says where one
is on the other:

| Field | What it is |
| --- | --- |
| `at` | A place in the song |
| `id`, `cookie` | The clock of the inputs and the run of PipeWire, as in the [recorder's state](README.md#the-clock-in-the-state) |
| `position` | That clock when the frame `at` left the return. The buffers that PipeWire knows are in it |
| `doubt` | How far `position` can be from the truth, in milliseconds |

`anchors` is empty until the player has compared the clocks for 32 cycles of the
`Sink`. It goes on comparing and takes the median, so the last entry gets better
while the run lasts, and also after it. The page can take the place of a take from
`stopped`.

Another entry follows after a `jump`, and after a break that moved the song on
that clock. An entry holds from its `at` to the `at` of the next one.

`control` puts the take into the song with one line of each stream. With

- `frame` and `position` from the `clock` of the recorder,
- `at` and `anchor` from the last entry of `anchors`, where `anchor` is its
  `position`,
- `roundTrip` in frames, which nobody's clock has,

the first frame `F` of a take in the files belongs to this place in the song:

```
place = at + round((F - frame - (anchor - position) - roundTrip) * songRate / fileRate)
```

For example, the recorder says that the frame 14400000 is at the position 62160000.
The player says that the place -120000 went out at the position 62160000. The round
trip is 288 frames. A sound that somebody made on beat 1, at the place 0, is then in
the files at 14400000 + 120000 + 288 = 14520288.

The two lines have to have the same `id` and the same `cookie`. If they don't,
`control` waits for the next line of the recorder.

- When an entry differs from the one before it by more than 1 ms, the take becomes
  two takes of one layer, the second one over the first. The same goes for a break
  in the recorder's `clock`.
- When there is no entry, or `doubt` is more than 3 ms, the take keeps the place
  that `now` gives, and the page says that it can be late.

## `DELETE /load`

Unloads the song, ends what plays, and closes the stream to the `Sink`. The state is
`idle` afterwards, and the answer is 204, also when nothing was loaded. `control` sends
it when somebody leaves the page of a song.

## `GET /sounds`

`GET /sounds?recording=<uid>&directory=<directory>` says where each file of a session
has sound, so that `control` can make a layer of each input when somebody opens an old
session as a song. Nothing has to be loaded. `directory` is below `--archive`, and absent
while the archive doesn't have the session. The answer is JSON, as in
[`testdata/play-sounds.json`](testdata/play-sounds.json).

For a session with notes of Sequencers, `control` adds `pods`, the name of their directory
in the outbox, and `podsDirectory`, the one below `--archive`, as soon as there is one. A
player from before these parameters ignores them.

| Field | What it is |
| --- | --- |
| `sampleRate`, `frames` | The rate and the length of the files |
| `sounds` | By the name of each file with sound in it, its first and last stretch of a second: `from` and `to`, in frames of the files. A second counts from -45 dBFS on. `heard` is the first sample in that first second that is as loud, and it is absent when the player can't tell. `control` looks for the first bar of the song from there |
| `delay` | How many frames after its note a Sequencer sounds in the files. Absent when the player can't tell |
| `delayUnfinished` | True when the player ended the search early, as in [`testdata/play-sounds-unfinished.json`](testdata/play-sounds-unfinished.json). A `delay` beside it is the best one so far, and another request can have a better one |

`control` moves the bars of the song by `delay`, because everybody played to what they
heard. Without it, the bars stay on the beats of `status.tempo`. `control` keeps an answer
until it restarts, but one with `delayUnfinished` only until somebody leaves the session.

- **The player compares notes with attacks.** For each Sequencer and each track with sound,
  it reads up to 120 moments from the whole session, and looks for an attack from 3 ms before
  the note to 45 ms after it. At least 12 attacks, and half of all that it found, have to be
  within 3 ms of each other. Those of a person who plays along are further apart.
- **The Sequencer with the most of these decides.** When several tracks have it, the
  earliest one counts, because a microphone hears a loudspeaker later. The first 24 moments
  of every track say which tracks are worth the rest, and which one comes first.
- **It never holds up the answer for long.** The notes come from `notes.jsonl` in the outbox
  or from the MIDI files in the archive. If they are missing or broken, the answer has no
  `delay`. After 3 seconds, it has the best one so far. Up to 8 reads run at one time, because
  a read from a share mostly waits. They are in threads of their own, with a low priority for
  the CPU and the disk. No sound passes through these threads.
- **Playback comes first.** The search ends for good when the client leaves, when a
  `PUT /load` or a `PUT /play` arrives, or when the player doesn't have the next 5 seconds of
  a loaded song. Only the reads that the disk already has, at most 8 short ones, still finish.

It reads `overview.jsonl`, and the files themselves for a session without one. The status
is 400 for a name that would leave its directory, 404 when the session isn't there, and
503 when it already reads two sessions.

## `GET /waves`

`GET /waves?layer=l1&from=0&step=4800&count=600` has the wave of one layer for the
screen: the highest level in each stretch of `step` frames of the song. The mix
doesn't change it. The answer is a stream of JSON lines, as in
[`testdata/play-waves.jsonl`](testdata/play-waves.jsonl). A line comes as soon as
the player has read that far, and the answer ends with the last one.

| Field | What it is |
| --- | --- |
| `layer`, `step` | From the request |
| `from` | The place of the first value of this line |
| `peaks` | In dBFS. `null` is silence, and a stretch without a file |

`step` is at least 480, and `count` at most 4096. When a load changes the layer,
the answer ends early, and the client asks again. The sound of the layers comes
before the waves. For a session in the archive, the first lines come from
[`overview.jsonl`](README.md#the-overview-in-the-archive) at once, with one value
for each second repeated, and the same places then come again from the files. A later
line for a place replaces the earlier one.

| Status | Meaning |
| --- | --- |
| 200 | The stream |
| 400 | A parameter is missing or out of range |
| 404 | No such layer is loaded |
| 503 | 16 clients read already |

## `recorder measure`

`recorder measure` finds `roundTrip`. Somebody connects an output of the mixer that
has the return on it to an input. The command plays 8 bursts on the return, finds them in
that input, and ends.

| Flag | What it is | Default |
| --- | --- | --- |
| `--source-node NAME`, `--return CHANNELS` | As for `play` | Required |
| `--in CHANNEL` | The channel of the `Source` that the cable goes to | Required |
| `--report PATH` | The file for the result | `/dev/termination-log` |

[`testdata/report-measure.json`](testdata/report-measure.json) is the result:
`roundTrip`, as `spec.layers.roundTrip` of a `Recorder` takes it, the number of
`bursts` that it found, and their `spread`. The command has the exit status 1 and
one line of text when it found fewer than 6, or when they are more than 1 ms apart.
