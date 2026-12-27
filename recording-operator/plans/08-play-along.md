# 08, Play along

Proposed on 2026-12-27. Nothing is built.

People practice to a song that has their own part in it. We want to take the
singer or the guitar out of any song while it plays, from any app, so that a
person can play that part. The song comes into the mixer as it does today. A
program on the studio's machine splits it into parts and sends it back without
the ones that somebody turned off.

## What we measured

We tried two models that split a song into vocals, drums, bass, guitar, piano,
and the rest. A person played with `htdemucs_6s` in a demo and wants to go on
with it.

- **It keeps up on a laptop's processor.** On an i7-12700H with 6 threads, one
  step took 2.1 seconds, for any length up to its window of 7.8 seconds. New
  steps every 3 seconds with 1 second of look-ahead gave 6.5 seconds from the
  phone to the ear. 14 threads were slower than 6.
- **Short steps cost little quality.** The song without its guitar was the same
  as with the whole song known, to 21 dB.
- **A graphics chip is faster, and can hang.** An Intel chip took 1.15 seconds
  for a step, for 3.4 seconds in all. Once the kernel reset it in the middle of
  a step, and the process died.
- **`BS-RoFormer-SW` was only 0.5 dB better** on the one song that we could
  check, and took 7 times as long as the song.

## The design

```yaml
spec:
  playAlong:
    backingTrack: phone
    model: { image: registry.example.com/htdemucs-6s:1 }
    without: [vocals, guitar]
```

`backingTrack` names one of the `Studio`'s
([`studio-operator` plan 02](../../studio-operator/plans/02-backing-tracks.md)).

### The splitter

The splitter is a program and an image of its own, in `splitter/`. The operator
runs it in one pod for as long as `playAlong` is set.

- **It sleeps while the song is silent.** A pod that starts at the first sound
  would lose the start of the song. The sound wakes the model, and not the pod.
- **It subtracts.** What a player hears is the song minus the parts that are
  out. With nothing out, it is the song itself, with the same delay, so a key
  never makes the song jump.
- **It computes every part all the time,** so a key works at once and not after
  the delay.
- **After a slow step, the next one takes everything that has arrived.** A busy
  machine then makes the delay longer, and the splitter doesn't fall further
  and further behind.
- **It gives way to the recorder.** It has a limit on its processor time and a
  lower priority. It starts on the processor. A graphics chip can come later.

The pod claims the return's `Sink`. It can't claim the `Source`, because an
audio claim is exclusive and a session needs that one. It reads the `Source`
through the PipeWire that the claim gives it. Both sides of the card then have
one clock, so the two never drift apart.

### The model

The model is in an image that has only files, which the pod mounts as a volume,
like the star catalogs of `celestial/`. One of the files says what the parts are
called, in which order they come, and how long the window is. The screen, the
keys, and the recorder read the parts from there, so another model needs no
change in them.

No one has clearly licensed the weights of `htdemucs_6s` for others to share.
The license of its project is about the code. So the repository will have the
recipe of the image, and we won't publish the image until that is settled. A
person builds it for a registry of their own.

### The keys

V, G, D, B, P, and O take a part out and bring it back. A key changes
`spec.playAlong.without`, and the splitter and the screen follow it from there.
So the choice outlives a restart, and `kubectl` can change it too.

`control` reads only the space bar today. The kernel hides every other key from
it, because somebody could type a password on that keyboard. With `playAlong`,
it will also get the keys of the parts, and still no others. It logs none of
them.

### The screen

The backing track keeps its one row, and a line under it has the keys and the
names of the parts. A part that is out is dim and struck through. Nothing else
on the page moves. The wave is what the player hears, at the time that they hear
it, so it lines up with the wave of the player.

The tuner leaves the channels of a backing track out, as it does with the
returns of an instrument.

### In a recording

A player plays to what they hear, some seconds after the phone sent it. So the
song has to be saved as late as it was heard. The splitter offers the song and
each part to PipeWire, before anything is taken out, at the instant that it
sends the sound back. The recorder takes them as more tracks on the same clock:

- **The channels of the phone** are saved as today. The recording then needs
  nothing from the splitter.
- **The whole song and its parts** are saved in time with the player.
- **`session.yaml`** gets the model's name, and which parts were out and when.

The mixer and the USB interface add some milliseconds between the splitter and
the ear. We'll measure that once with a tone, and correct for it.

The rule for MIDI holds here too: the audio never waits for the splitter. A
splitter that is missing or dies costs its own tracks and nothing else.

The song and six parts are 14 more mono tracks, about 7 GB an hour as WAV.

## What we set aside

- **A pod that starts with the music.** See above.
- **A row for each part on the screen.** It makes every row smaller, and a
  player sets the parts once and then plays.
- **Only what was heard, in the recording.** Nobody could bring the guitar back.
- **The splitter in the recorder.** A model that hangs must not end a session.
- **A component of its own.** The screen, the keys, and the tracks are here. The
  splitter has its own directory, so it can move out.

## How we'll prove it

A song goes through the splitter in a test with a tiny model that is a set of
filters, and comes out complete with nothing out. Another test makes a step
slow, and checks that the delay recovers. The recorder's tests end the splitter
in the middle of a session, and compare the other tracks.

On a machine with a mixer: play a song and turn parts off, with and without a
session. Kill the splitter during a session and look for gaps. Record a click
that plays through the returns and back into an input, and measure how far
apart the two are in the files.
