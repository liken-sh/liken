---
name: write-a-sequencer
description: "Write a program that follows a MidiClock and plays an instrument, step by step around the click of midi-operator: open the cable, find the bar, count the ticks, end every note, list the patterns and the forms in /sequencer.yaml, hear a keyboard or another Sequencer, and build the image that a Sequencer runs. Use when writing or debugging an image that follows a MIDI clock, or when a Sequencer reports PatternsRefused."
---

This skill is the guide at https://liken.sh/midi/docs/guides/write-a-sequencer/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Write a sequencer

A sequencer reads a clock and writes notes. Any language that can read
and write a file will do. This guide goes through the
[click](https://github.com/liken-sh/liken/tree/main/midi-operator/click/src)
of `midi-operator`, a small Rust program that plays a wood block on each
beat. `main.rs` opens the devices and waits for them, and `click.rs` knows
the clock and the notes.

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

Each entry brings its own two variables. For `chords` and `drums`, the program gets
`MIDI_DEVICE_CHORDS` and `MIDI_DEVICE_DRUMS`, which are two devices, and
`MIDI_CHANNEL_CHORDS` and `MIDI_CHANNEL_DRUMS` for those with a `channel`.

The device brings every channel of the port, so ignore the others. It can also bring ticks,
Start, Stop, and Program Change, which are for somebody else. Your program takes the beat and
its pattern only from `MIDI_DEVICE_CLOCK`. Say in your
documentation which names your program knows, and end with an error when
one is missing that it can't play without.

The device is there from the start, and the port behind it can come and go while
your program runs. It can be a keyboard or another `Sequencer`:

- **Before the port is there, the device brings nothing.** So play without it, and
  don't wait for the first note.
- **When a keyboard is unplugged, or is in another USB port now,** the device
  brings "all notes off" (controller 123) on each channel, and no note off for
  the keys that were down.
- **When another `Sequencer` leaves or is muted,** the device brings "all notes off"
  on its channel, and then nothing until it plays again. It can also just
  have a rest, so silence doesn't say that it's gone.

The container runs as the user of its image, with no privileges, no
Linux capabilities, and no token for the API server. It can use 256 MiB
of memory. When the program ends, the kubelet starts it again.

## The crates

The standard library of Rust has no `poll` and no signals, so the click
takes them from two crates. This is a `Cargo.toml` for a copy of it:

```toml
[package]
name = "click"
version = "0.1.0"
edition = "2024"

[dependencies]
rustix = { version = "1", features = ["event", "fs"] }
signal-hook = "0.4"
```

## 1. Listen for SIGTERM, then open the clock

The kubelet sends `SIGTERM` when the pod has to end. Your program is
process 1 of its container, and Linux drops a signal that process 1 has no
handler for. The program then plays on until the kubelet kills it. So set
up the handler before anything that can take time, such as opening a
device. The click's handler writes a byte to a socket:

```rust
    let (ending, signal) = UnixStream::pair().map_err(|error| error.to_string())?;
    for each in [SIGTERM, SIGINT] {
        let signal = signal.try_clone().map_err(|error| error.to_string())?;
        pipe::register(each, signal).map_err(|error| error.to_string())?;
    }
```

A cable delivers nothing until its reader reads for the first time. So
open the clock next, and read all the time. When both variables name one
device, open it once, to read and write:

```rust
    let (from, to) = (variable("MIDI_DEVICE_CLOCK"), variable("MIDI_DEVICE_OUT"));
    let clock = open(&from, OpenOptions::new().read(true).write(from == to))
```

Then wait for the clock and for `SIGTERM` at the same time. The click
waits for its device and its socket with one `poll`.

## 2. Take the bytes apart

A read can return half a message, or three. A tick, `F8`, can come
between the bytes of another message. So look at each byte alone:

```rust
            0xF8 => self.timing_clock(),
            0xFC => self.stop(),
```

The other messages have several bytes. The click collects them, and acts
when one is complete.

## 3. Wait for a bar

The Bar Marker says that the next tick begins a bar, and which one. The
click waits for it, so one that starts in the middle of a song comes in
at the next bar. The number is 0 or negative in a count-in:

```rust
                    bar => (self.begins, self.count_in) = (true, bar == 0 || bar > 0x2000),
```

The Time Signature comes before it, and says how many ticks a beat has:
24 for a quarter note, and 12 for an eighth.

```rust
                self.ticks_per_beat = 96_u32.checked_shr(unit.into()).unwrap_or(0).max(1);
```

## 4. Count the ticks

Each tick is a 24th of a quarter note. The click begins a note on the
first tick of each beat, and ends it half a beat later:

```rust
        let in_beat = self.tick % self.beat;
        if self.tick == 0 {
            self.strike(HIGH_WOOD_BLOCK, 112);
        } else if in_beat == 0 {
            self.strike(LOW_WOOD_BLOCK, 88);
        } else if in_beat == self.beat / 2 {
            self.release();
        }
        self.tick += 1;
```

It needs no timer, so it stays in time when the tempo changes.

A note is three bytes: what happens and on which channel, the note, and
how hard it's struck. The channel counts from 0 there, so channel 10 is
`99`:

```rust
            self.messages.push([0x90 | self.channel, note, velocity]);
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

```rust
    pub fn stop(&mut self) {
        self.release();
        (self.playing, self.begins) = (false, false);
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

```rust
            [0xC0..=0xCF, program] => {
                if program < 2 {
                    self.next_pattern = program == 1;
                }
                self.message.truncate(1);
            }
```

The kernel leaves out a first byte that repeats, so the click keeps that one.

When `spec.pattern` is empty or isn't in the list, the message depends on your
[forms](#list-its-forms):

- **With forms,** the operator sends the lowest `program` of the list. So start
  with that pattern.
- **Without forms,** no message comes. Your program starts with a default of its
  own, and goes on with the last pattern when somebody takes `spec.pattern` out.

## List its forms

A form says what your program does with a pattern in larger circles, such as a
fill every 8 bars. If it has forms, list them in the same file:

```yaml
patterns:
  - { name: backbeat, style: rock, program: 1, beats: 4, unit: 4 }
  - { name: one-big-fill, style: rock, program: 2, beats: 4, unit: 4, form: plain }
forms:
  - { name: plain, number: 1 }
  - { name: signpost, number: 2, beats: 4, unit: 4, defaultFor: [rock] }
```

| Field | Meaning |
|---|---|
| `name` | What a person writes in `spec.form`. Have one that is called `plain`, which adds nothing to the pattern |
| `number` | What the operator sends, from 1 to 127 |
| `beats` and `unit` | The meter. Without it, the form goes with patterns in every meter |
| `defaultFor` | The styles whose patterns play this form while `spec.form` is empty |
| `form` of a pattern | The default of this pattern, which wins over the one of its style |

The operator sends Control Change 3 on your channel, with the number as the
value. It comes in the cable of the clock, when `spec.form` changes and once in
each bar, as the Program Change does. So `B9 03 02` is form 2 on channel 10.

- **The value 0 is the default.** Your program finds it: the `form` of the
  pattern, or else the form of its style, or else `plain`.
- **Play the new form from the next bar on.**
- **Play `plain` in place of a form that is in another meter than the clock.**
  `status.form` says the same.
- **The message comes without `spec.pattern` too.** A program whose image lists
  no forms never gets it.

## The limits of the file

The file can have at most 64 KiB, 128 patterns, and 127 forms. A list of forms
needs at least one pattern beside it. The operator refuses a
larger file, or one that isn't YAML, with the reason `PatternsRefused`.
Your program still runs. Without a file, `spec.pattern` has nothing to
select.

## Play files of a person

A `Sequencer` with `files` gives your program somebody's own files, such as
[songs](https://liken.sh/midi/docs/guides/play-a-midi-file/). The operator mounts two directories:

- `/files` has the files, and your program can only read them.
- `/list` is empty. Write what you can play to `/list/sequencer.yaml`, in the
  form above, with the forms if you have some. The operator ignores the list of the image then.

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

An image with nothing but a static program is small, and starts fast. The
flag `crt-static` puts the C library into the program. `--locked` needs the
file `Cargo.lock`, which `cargo generate-lockfile` makes:

```dockerfile
FROM rust AS build
WORKDIR /src
COPY . .
ENV RUSTFLAGS="-C target-feature=+crt-static"
RUN cargo build --release --locked --target "$(rustc --print host-tuple)" \
    && cp target/*/release/click /click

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
