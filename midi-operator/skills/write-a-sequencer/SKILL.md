---
name: write-a-sequencer
description: "Write a program that follows a MidiClock and plays an instrument, step by step around the click of midi-operator: open the cable, find the bar, count the ticks, end every note, list the patterns in /sequencer.yaml, and build the image that a Sequencer runs. Use when writing or debugging an image that follows a MIDI clock, or when a Sequencer reports PatternsRefused."
---

This skill is the guide at https://liken.sh/midi/docs/guides/write-a-sequencer/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Write a sequencer

A sequencer reads a clock and writes notes. Any language that can read
and write a file will do. This guide goes through the
[click](https://github.com/liken-sh/liken/blob/main/midi-operator/click/main.go)
of `midi-operator`, one Go file that uses only the standard library. It
plays a wood block on each beat.

[Clock messages](https://liken.sh/midi/docs/reference/clock-messages/) has the bytes of each
message.

## What the program gets

A [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) sets three variables:

| Variable | Value |
|---|---|
| `MIDI_DEVICE_CLOCK` | the MIDI device to read the clock from, such as `/dev/snd/midiC2D0` |
| `MIDI_DEVICE_OUT` | the MIDI device to write the notes to, which can be the same one |
| `MIDI_CHANNEL_OUT` | the channel to play on, from 1 to 16 |

A `Sequencer` with
[`hears`](https://liken.sh/midi/docs/guides/run-a-sequencer/#let-it-hear-a-keyboard) sets more
of them, with the name of each entry in capitals. For the entry `chords`:

| Variable | Value |
|---|---|
| `MIDI_DEVICE_CHORDS` | the MIDI device to read those notes from. It's never the clock's |
| `MIDI_CHANNEL_CHORDS` | the channel to listen to. Without a `channel` in the entry, the variable isn't there |

The device brings every channel of the port, so ignore the others. When
the keyboard is unplugged, it brings "all notes off" (controller 123) on
each channel, and no note off for the keys that were down. Say in your
documentation which names your program knows, and end with an error when
one is missing that it can't play without.

The container runs as the user of its image, with no privileges, no
Linux capabilities, and no token for the API server. It can use 256 MiB
of memory. When the program ends, the kubelet starts it again.

## 1. Open the clock first

A cable delivers nothing until its reader reads for the first time. So
open the clock before anything else, and read all the time. When both
variables name one device, open it once, to read and write:

```go
	from, to := env("MIDI_DEVICE_CLOCK"), env("MIDI_DEVICE_OUT")
	mode := os.O_RDONLY
	if from == to {
		mode = os.O_RDWR
	}
	clock, err := os.OpenFile(from, mode, 0)
```

## 2. Take the bytes apart

A read can return half a message, or three. A tick, `F8`, can come
between the bytes of another message. So look at each byte alone:

```go
	case b == 0xF8: // Timing Clock
		c.timingClock()
	case b == 0xFC: // Stop
		c.stop()
```

The other messages have several bytes. The click collects them, and acts
when one is complete.

## 3. Wait for a bar

The Bar Marker says that the next tick begins a bar, and which one. The
click waits for it, so one that starts in the middle of a song comes in
at the next bar. The number is 0 or negative in a count-in:

```go
		c.begins, c.countIn = true, bar == 0 || bar > 0x2000
```

The Time Signature comes before it, and says how many ticks a beat has:
24 for a quarter note, and 12 for an eighth.

```go
		c.ticksPerBeat = max(96>>m[7], 1)
```

## 4. Count the ticks

Each tick is a 24th of a quarter note. The click begins a note on the
first tick of each beat, and ends it half a beat later:

```go
	switch c.tick % c.beat {
	case 0:
		if c.tick == 0 {
			c.strike(highWoodBlock, 112)
		} else {
			c.strike(lowWoodBlock, 88)
		}
	case c.beat / 2:
		c.release()
	}
	c.tick++
```

It needs no timer, so it stays in time when the tempo changes.

A note is three bytes: what happens and on which channel, the note, and
how hard it's struck. The channel counts from 0 there, so channel 10 is
`99`:

```go
		c.send(0x90|c.channel, note, velocity)
```

**Write the important notes first.** A synthesizer plays the notes of
one beat one after another, some milliseconds apart. A program that
plays the drums writes the kick and the snare first and the cymbals
last.

**Play on your own channel only.** The operator ends the notes there when
your program ends, and on no other channel.

## 5. End every note

A note sounds until something ends it. End yours in three cases:

- when a Stop comes;
- when no tick has come for 600 ms, because the sender is gone. A sender
  that is still there can be half a second late
  ([Clock messages](https://liken.sh/midi/docs/reference/clock-messages/#for-a-follower)).
  Look once more a few milliseconds later, because your own program may
  have stood still;
- when the program gets `SIGTERM`, before it exits.

A cable can lose the end of a note, and your program can't know. Many bass
and lead sounds play one note at a time, with legato. The synthesizer takes
the lost note for one that is still held, and the notes after it stay
silent. So when your program plays such a sound, send "all notes off"
(controller 123) on your channel in a rest once in each bar.

```go
func (c *click) stop() {
	c.release()
	c.playing, c.begins = false, false
}
```

## List its patterns

A program that plays several things lists them in the file
`/sequencer.yaml` of its image. This is the click's:

```yaml
patterns:
  - { name: count-in, program: 1 }
  - { name: every-beat, program: 2 }
```

An entry can also have `style`, the meter as `beats` and `unit`, and the
tempo that it was written for, `quarterNotesPerMinute`. A pattern without
a meter fits every meter.

The operator sends `program`, from 1 to 128, as a MIDI Program Change on
your channel, when `spec.pattern` changes and once in each bar. The
message counts from 0. Play the new pattern from the next bar on:

```go
	case len(m) == 2 && m[0]&0xF0 == 0xC0: // Program Change, from the next bar on
		if m[1] < 2 {
			c.nextPattern = m[1] == 1
		}
		c.message = m[:1] // The kernel leaves out a first byte that repeats.
```

The file can have at most 64 KiB and 128 patterns. The operator refuses a
larger file, or one that isn't YAML, with the reason `PatternsRefused`.
Your program still runs. Without a file, `spec.pattern` has nothing to
select.

## Play files of a person

A `Sequencer` with `files` gives your program somebody's own files, such as
[songs](https://liken.sh/midi/docs/guides/play-a-midi-file/). The operator mounts two directories:

- `/files` has the files, and your program can only read them.
- `/list` is empty. Write what you can play to `/list/sequencer.yaml`, in the
  form above. The operator ignores the list of the image then.

Write the list again when the files change. Write it under another name
first, and then rename it, so that nobody reads half of it. A file keeps its
`program` while it exists, because the operator says that number again in each
bar. For a file that can't play, add an entry with the reason, which `Ready`
shows:

```yaml
refused:
  - { file: song.mid, why: the file is cut off in the middle }
```

While `spec.pattern` is empty, play the first entry that is in the clock's meter. `status.pattern`
names that one.

Don't end your program because of a bad file. The others can still play.

## Build the image

```dockerfile
FROM golang AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /click .

FROM scratch
COPY --from=build /click /click
COPY sequencer.yaml /sequencer.yaml
USER 65534:65534
ENTRYPOINT ["/click"]
```

Push it to a registry that the cluster can pull from, and
[declare a `Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/#declare-one) with
its name.

## Where to go from here

A clock can also say the chords of a song that goes around.
[Follow a chord loop](https://liken.sh/midi/docs/guides/follow-a-chord-loop/) shows how your
program reads them, leads to the next chord, and begins its pattern with
the loop.

To play [MIDI files](https://liken.sh/midi/docs/guides/play-a-midi-file/) or drums, you don't need a
program of your own. For drums, add your MIDI files
to our drums, as
[their README](https://github.com/liken-sh/liken/blob/main/midi-operator/drums/README.md)
shows. For a bass line, write a few lines of text, as
[the README of the bass](https://github.com/liken-sh/liken/blob/main/midi-operator/bass/README.md)
shows.
