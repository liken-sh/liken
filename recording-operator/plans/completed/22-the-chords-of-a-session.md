# 22, The chords of a session

Proposed and built on 2026-12-31.

The chord finder names chords while somebody plays, and its names are gone when the session
ends. Somebody who opens the tracks a week later has to find the chords again by ear. The
archive has all the sound, and the finder knows a chord better when it has heard what came
after it. So the best time to name the chords of a session is after it.

## The design

**A `Job` of its own names the chords, after the archive has the session.** It starts when
`Archived` is `True`, so the audio is copied and verified first, and the archive's own `Job`
is the same as without chords. The first container of its pod is the operator's binary with
the argument `name-chords`. It reads the tracks in the archive and writes `chords.yaml` beside
`session.yaml`. The second one is the recorder's `archive`, which writes `session.yaml` again and lists
the file there with its size and its hash. It has done the same for new markers all along.

**No fault of the chords touches the session.** The first container has no way to the outbox. A
fault changes `ChordsSaved` and `status.chords`, and never `Archived` or `phase`. A fault that can go away repeats
like one of the archive, and `recording.liken.sh/retry-archive` starts another try. A deleted
`Recording` waits for a `Job` that works, and for none that failed or can't start.

**The `Recording` says whose chords it wants.** `spec.chords` has the same `inputs` and `model`
as the `Recorder`, and the key that starts a session copies them. So a session keeps what the
`Recorder` had at its start, one from `kubectl` needs no `Recorder`, and one without the field has
no chords and no condition. `status.snapshot.chords` has the tracks of each name, from the
`Studio` at the start of the session. A name without a track makes `ChordsSaved` `False`, and
the others are saved.

**The file is YAML with one line for each chord.** A person can read it, `grep` finds a chord,
and any program with a YAML library reads it. Each line has the place and the length in samples of the files
and as a time, as in `session.yaml`. The inputs are apart, in the order of the field. A name that isn't sure
isn't in the file, because a wrong chord costs a reader more than a gap.

**A file that exists stays.** Somebody can correct a name in it. A retry doesn't write it again,
and each new `session.yaml` has the hash of the file as it is then. A file of another session is never replaced.

**One program at a time writes `session.yaml`.** When the markers change while the chords are being
named, the operator deletes that `Job`, waits until it is gone, writes the markers, and starts it again.

**The takes of a song stay in `session.yaml`.** Somebody can delete a layer or the `Song` between the
archive and the chords. So the `Job` uses the session file that the archive's `Job` had, and what it writes
again is the same. When that file is gone, a session without a `Song` gets a new one with the same content.
One with a `Song` gets no `Job`, and `ChordsSaved` says why, because a new file could have fewer takes. A new marker makes
the archive write the file again, and the chords go on.

**The length of a session costs time and no memory.** The finder reads the tracks once, in
pieces of 0.1 seconds. On a laptop in 2026, ten minutes of playing took about 20 seconds for each
input and 35 MB in all, and a 12-hour file with 90 minutes of playing took 3 minutes and 47 MB. Silence costs
almost nothing. The pod asks for little of a core and has the low priority of the tuner, so the next
session on the same machine comes first.

## What we set aside

- **One more container in the archive's `Job`.** A pod that can't start because of the
  chords, such as for the image of a model, would keep the audio in the outbox.
- **The chords in `session.yaml`.** The recorder writes that file, and a long session has
  thousands of chords. The wiring and the markers would be hard to find among them.
- **The names that the live finder had.** They need a screen, they are gone with its pod,
  and they are the ones of a program that hadn't heard the rest yet.
- **A field of the session file that asks for the chords.** An older recorder refuses a whole session file for
  a field that it doesn't know. So the recorder lists the file when it is there.
- **A reference to the `Recorder`.** It can change or be gone when the session ends.

## Limits

- The chords come from the sound, also those of an instrument whose notes the session saves. The live view
  takes them from the notes, so the two can differ.
- The operator doesn't name the chords of a finished session again, such as for a better model.
- A session from before this release has no chords.
