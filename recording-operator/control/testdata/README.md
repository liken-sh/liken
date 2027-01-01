# The reference cases of control

`control` and `follow-clock` were Go programs. These files have what they did, and the tests do
the same again. Nobody can make them new, because the Go programs are gone. When the behavior
changes on purpose, take out the cases that don't fit, or change exactly the answers that differ,
and write a test for the new behavior.

Since the port, some answers are no longer the ones of Go. The foot, the keys, and the actions
don't have `l` and `backspace` when the loop that somebody teaches ends with this bar anyway, `f`
near a section while the song plays, `f` in a song without sound, and the digits after somebody
deleted the only layer or while nobody hears the layers. The help of the live view has no
`backspace`, and no `l` while the clock stops.

In Go, somebody who taught a loop chose its length first. Now the loop is as long as they play
(`../plans/completed/26-a-loop-as-long-as-somebody-plays.md`). So a case of `pages-1.jsonl.gz` and
`pages-2.jsonl.gz` ends before its first teaching, and the evenings with one are gone, except
`a-loop`, whose writes the tests of the operator need. The tests of the new way are in
`src/chords/teaching/tests.rs`.

The usual pads were others in Go: 36 was `left` and 37 `right`. So each Recorder with
`spec.pads` in these files has that list in `spec.pads.keys`. A pad does nothing any more in an open
bar when its square is empty, and none opens a bar. Eight hits in random evenings that did one of
these are presses of the key here, so that the rest of their evening stays.
`TestATapOfAPadCountsAtTheHit-0001` ends at its first tap in a song, because a pad doesn't select
the click now (`src/songs/click.rs`). The tests don't compare
`page.pads`, which Go didn't have. Its tests are in `src/pages/pads/tests.rs` and
`src/replay/every_key.rs`.

The files are JSON lines, and the large ones are packed with gzip. To look at one:

    zcat pages-1.jsonl.gz | head -c 3000

The packed cases are a choice from many more. They still run nearly every line that all of them
ran, and find nearly every fault that somebody planted to test the choice.

## `pages-1.jsonl.gz` and `pages-2.jsonl.gz`

`src/replay/` plays them to the pages, without a cluster or a clock. They are two files only
because of the size.

The cases come from the tests of the Go program and from random evenings: a program pressed random
keys, played random inputs, and let the player, the recorder, and the API server answer, fail, and
stall. Each one begins with a line that has its name, and one line for each call follows:

    {"case": "TestRecordsALayer-0001"}
    {"call": "press", "args": {...}, "facts": {...}, "effects": [...], "view": {...}}

- `call` is the method of `Pages`, such as `press`, `tick`, `answer`, or `draw`. `args` has its
  arguments, without the facts.
- `facts` has only the fields that differ from the line before, each one whole.
- `effects` is what the call asked for, in this order. For a change of a Song, `applied` is the
  spec after the change, and `meddled` is the spec after the change to a Song that somebody else
  changed first.
- `view` is what can be read afterwards, and has only what differs from the line before: the
  fields of the picture (`page.rows`, `page.header`), the keys, and when the next tick is due.
  `null` means that something is gone.

## `functions.jsonl.gz`

Random calls of the functions that no page calls, such as the rows of the inputs from the state of
a Studio and its Mixers. `call` is the name of the function, and the other fields are its arguments
and its answer. A line with `new` is one step of a sequence, and begins one when it is `true`.

## `evenings.jsonl.gz`

What went in and out of the whole program: a studio with its operator, a keyboard, the mixers, and
all the programs that `control` talks to, on a clock that only the tests move. `tests/evenings/`
plays them. Each evening begins with a line that has its name, and one line for each event follows:

    {"evening": "TestTheAPIServerRefusesTheChords-1"}
    {"at": 1797898509000000000, "kind": "write", "id": 5, "method": "PATCH", "path": "...", ...}

- `at` is when it happened. The events of one request or one connection have the same `id`.
- `object` is a change in the API server, and `watch-end`, `down`, `api`, and `network` are its
  faults.
- `write` is a request of `control` that changes something, and `written` is the answer.
- `ask` is a request of `control` to another program, and `answer`, `part`, and `over` are what it
  got.
- `dial`, `packet`, and `mixer-gone` are the meters of a mixer, and `node`, `keys`,
  `keyboard-gone`, and `allow` the keyboard.
- `line` is a line that the screen got, and `fetch` with `fetched` another request of the screen.

`control` has to send the same requests at the same time and to give the screen the same lines. When
several things happen at one moment, the test tries three orders of them. It compares no lines
right after the start and while a watch waits after a break, because those times are random. Each
line also has to be one that the screen can read.

The names that begin with `TestRecordEvenings` are the five evenings of
`recording-operator/testdata/evenings/`, with which the tests of the operator run.

## The files without gzip

- `answers.jsonl` has what `follow-clock` said and wrote for random Recorders
  (`tests/follow_clock/answers.rs`).
- `feeds/` has a script for each program that `control` listens to, with what `control` heard and
  sent. The programs answer late, refuse, hang, and go away (`tests/feeds/`).
- `room/` has short evenings of the live view: what the programs said, and the picture after it
  (`src/room/tests/evenings.rs`).
- `chords/` has what the chord finder and the tuner said about real sounds: strings that somebody
  plucks and strums, and a whole song, once as it is and once split (`src/chords/real_sounds.rs`).

## Values

- An instant is a number of nanoseconds since 1970, and `null` when it never was. In an object of
  Kubernetes it is RFC 3339.
- A duration is a number of nanoseconds.
- An infinite number is `"+Inf"` or `"-Inf"`.
- `null` and `[]` can mean different things.
- A number has the form that Go gives it, so a whole one has no point. The tests compare that too,
  because a reader that wants a whole number refuses `440.0`.
