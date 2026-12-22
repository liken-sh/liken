# `studio-screen`

`studio-screen` shows whether a studio is being recorded, on a monitor that
someone with an instrument can read from across the room.
`recording-operator` runs it beside `control`, in the pod of a `Recorder`
that has a `spec.screen`. `control` watches the cluster and the space bar,
and this program draws what `control` serves. It has no input, no Kubernetes
access, and no audio.

[Plan 01](../plans/completed/01-a-screen-with-a-space-bar.md) has the design
of both.

## What it shows

| State | The border | The page |
| --- | --- | --- |
| Ready | None | The tracks that a session records, and what became of the last one |
| Ready, and no session can start | None | The words Not ready, why, and what to do. There is no hint about the space bar |
| Ready, and `control` asks for a dark screen | None | Nothing. Every pixel is black |
| Starting | A thin pale line | That no audio has been saved yet |
| Recording | Solid red | The length of the session, and a level meter for each track |
| Interrupted | Solid amber | The reason, and the length so far |
| Stopping | Dashed red | That the room may still be recorded |
| Unknown | Dashed amber | Whether a session may be running, and why the screen can't tell |

A solid border is certain and a dashed one isn't. The state is always
written out too, so nobody has to tell the colors apart.

A meter runs from -60 to 0 dBFS. It rises at once and falls 20 dB in 1.5
seconds, and a mark and a number hold the highest peak for 2 seconds. A
track whose peak is below the scale shows `–` in place of the number.

- **`no signal`** in amber means that a track has stayed below -80 dBFS for
  10 seconds. Check its cable, its phantom power, and its mute button.
- **`CLIP`** on red means that a track reached full scale in the last 10
  seconds. The end of its bar then stays red until the session ends.

## The stream

The program reads `GET http://127.0.0.1:8081/screen`, which answers with one
JSON object on each line. Each line is the full picture. `testdata/` has an
example of every state, and the tests of both programs read those files.

| Field | Meaning |
| --- | --- |
| `state` | `ready`, `starting`, `recording`, `interrupted`, `stopping`, or `unknown` |
| `studio` | The name of the `Studio` |
| `message` | Why the state is what it is, or a warning. It can come with any state |
| `dark` | `true` asks for a black screen. It comes only with `ready`, and never with a `message` |
| `session.name` | The name of the active `Recording` |
| `session.seconds` | The length of the session. The screen counts on between lines while the state is `recording` |
| `session.gaps` | How many times audio was lost |
| `tracks[].name` | The name of a track, in the order of the session |
| `tracks[].peak` | The highest level since the line before, in dBFS |
| `last.state` | `saving`, `saved`, `failed`, or `empty` |
| `last.directory` | The directory of that session in the archive |
| `last.message` | Why that session isn't in the archive. It comes with `failed`, and with `saving` when something went wrong |
| `unsaved` | An older session, with the same fields as `last`. Its `state` is `failed`, or `saving` with a `message` |

An absent field means that there is nothing to say. A track has no `peak`
when nothing is being measured. A `ready` line that has a `message` and no
`tracks` is from a studio that can't start a session, for example because the
mixer is off. The screen then says Not ready and leaves out the hint about
the space bar.

`last` is always the newest session that is over. `unsaved` is there when an
older one isn't in the archive because of a fault. When there are several,
`control` sends one that needs a person before one that is tried again, and
the newest of those.

| `last.state` | The screen says |
| --- | --- |
| `saving` | That the session is being saved. With a `message`, that it isn't saved yet, and the message, which starts with the time of the next try when there is one |
| `saved` | The directory, in the corner |
| `failed` | That the session needs help, and the message |
| `empty` | That the session has no audio |

With `unsaved`, both sessions are on the page:

- When nothing is wrong with `last`, the sentence is about `unsaved`. The
  corner says what became of `last`: that it is saved, that it is being saved,
  or that it has no audio.
- When `last` has a fault too, the sentence is about `last`. A short one after
  it says that an older session isn't saved either, and names its directory.

An older screen ignores `unsaved` and says only what became of `last`. An
older `control` never sends it.

A screen that doesn't know a `last.state` says nothing about the session, so
an older one shows only Ready for `empty`. It also ignores the `message` of
`saving`.

A text that is too long for the page gets smaller, and then loses its end.

`control` decides when the screen is dark, and the rest of a dark line is
still the full picture. During an update, the two programs can be of
different versions, and the screen is then lit. An older screen ignores
`dark` and shows Ready, and an older `control` never sends it. The screen
also ignores `dark` in a line with another state or with a `message`. A
dark screen lights up for Unknown like any other, so it is never black
because the stream ended.

The screen ignores a field that it doesn't know. It shows Unknown in each of
these cases, and never the state of an old line:

- The line has a `state` that it doesn't know, or it can't read the line.
- The line contradicts itself: a `ready` line that has a `session`, or a
  `recording` line that has none.
- The stream ended or didn't open. It tries again every half second.
- No line has arrived for 5 seconds. `control` has to repeat its line at
  least every second when nothing changes.

The first reason stays on the screen until the next good line. A line can be
at most 1 MiB long, and a longer one ends the stream. When `session.seconds`
stays the same for 5 seconds during Recording, the time stands still until it
changes.

## Running it

The pod passes no flags. `--help` lists the ones for a workstation. This
shows an example in a window of its own:

```sh
(printf 'HTTP/1.1 200 OK\r\n\r\n'; while cat testdata/recording.json; do sleep 1; done) | nc -l -N 127.0.0.1 8081 &
cargo run
```

| Variable | Meaning |
| --- | --- |
| `IDLE_WINDOW_GRACE_SECONDS` | How long the program waits for a window, or shows an old picture, before it starts again. The operator sets it. Unset, the program waits forever |

When the compositor restarts, the program loses its window and can't get
another one. With the variable set, its first process runs the rest as a
child and starts the child again when the compositor answers. The container
then doesn't restart, and the kubelet's backoff doesn't leave the monitor
dark.

## When it can't draw

A compositor keeps showing the last picture of a program that no longer
draws, and that picture could say Ready while a session runs. So the program
ends when its window has been out of date for longer than
`IDLE_WINDOW_GRACE_SECONDS`, and the kubelet starts the container again. This
happens after a lost GPU device or a driver that hangs. A window that is
covered, or whose monitor is off, still draws and stays.

| Exit code | Meaning |
| --- | --- |
| 1 | The compositor went away, and the grace period isn't set |
| 2 | A flag is wrong |
| 7 | The compositor gave the program no window within the grace period |
| 8 | The window showed an old picture, or a signal such as SIGSTOP stopped the program |

## How often it draws

The page draws only when something on it changes. While meters move, it
draws at most 20 times a second. A dark screen is one picture, and the
program goes on to check that its window is up to date.

## Checks

`make test` runs what CI runs. It needs `cage`, `wlr-randr`, and a Vulkan
device, and Mesa's lavapipe is enough. `make pictures` writes a PNG file of
every example to `target/pictures/`. Look at them after a change to the page.
