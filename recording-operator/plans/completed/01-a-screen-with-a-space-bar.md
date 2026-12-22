# 01, A screen with a space bar

Proposed and built on 2026-12-21. The drill in "How we'll prove it" ran on
the same day, on a `liken` laptop with an XR18 connected by USB. Six
sessions, started and stopped by presses written to the evdev node of the
laptop's keyboard, had no gaps and were archived. The first press created its
`Recording` within a second, and the screen went through Starting,
Recording, and Ready with the last session's folder. A microphone channel
without a signal said so after 10 seconds. The highest level of each second
on `GET /screen` was within 0.1 dB of the archived files, for tones that
reached -50 dBFS on one channel and -57 dBFS on another. The pictures came
from `display-operator`'s screen capture. No finger pressed the key, and the
drill didn't cover a lost GPU device, an API server that goes silent, or a
time limit that ends a session.

## The problem

Starting a session takes a manifest and `kubectl`, and nothing in the room
shows whether one is running. The same room can also be somebody's office,
so a recorder that starts by itself would save conversations that nobody
meant to record. You should have to press a key to start, press it again to
stop, and be able to see from across the room which of the two you did last.

This plan builds the `studio-screen` of [root plan 98](../../../plans/98-recording-a-practice-session.md)
for a computer that has a keyboard and a monitor, such as a laptop beside
the mixer. The MQTT bus of that plan isn't needed for one keyboard and one
screen, and it stays unbuilt.

## The `Recorder`

`Recorder` is a namespaced kind in `recording.liken.sh/v1alpha1`. It has the
settings that every session of a studio repeats, and the screen that starts
one.

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recorder
metadata:
  name: practice
spec:
  studio: practice-room
  channels:
    exclude: [talkback]
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
  maxDuration: 12h
  screen:
    resourceClaimTemplateName: practice-screen
```

- **The session's fields** mean what they mean in a `Recording`, and a new
  session copies them. An edit applies to the next session. `studio` can't
  change, because the screen would then show another room than the one that
  is being recorded.
- **`maxDuration`** ends [a session that nobody stops](#a-session-that-nobody-stops).
- **`screen`** is optional. It names a `ResourceClaimTemplate` with three
  requests, `display`, `render`, and `keyboard`. You select the hardware
  there, in the same way as for a pod of your own.

A press creates a `Recording`, as `kubectl create job --from=cronjob/...`
creates a `Job`. The next press sets its `spec.armed` to false. We considered
a field `spec.recording` on the `Recorder` that a press would switch. If
somebody then ended the `Recording` itself, the field would still ask for a
session, and the operator would have to either start another one or ignore
its own spec.

The `Recording` has no owner reference to the `Recorder`, because it is the
record of a session and has to outlive the settings. Deleting a `Recorder`
removes the screen and doesn't end a session.

## The screen shows what is true

The screen shows any active `Recording` of the `Studio`, whoever created it,
and a press ends it. A microphone that is being recorded is what a person in
the room needs to know about, and not which object asked for it.

| The screen shows | When |
| --- | --- |
| Ready | No `Recording` of the `Studio` is active |
| Starting | One is active, and no audio has been saved yet |
| Recording | The recorder says that it is saving audio |
| Interrupted | The session has audio, and the recorder says why it saves none now |
| Stopping | The session was disarmed, and the recorder is still finishing |
| Unknown | The screen can't reach the API server or the recorder |

Recording has a thick red border, the length of the session in large digits,
and a level meter for each track, so a microphone that is unplugged is
visible while there is still time to fix it. Unknown never looks like Ready,
because a session may be running. Below the state, the screen says whether
the last session is being saved, is verified in the archive, or needs help.

The screen doesn't change when you press the key. It changes when the
cluster does, so a press that had no effect is visible too. A second press
within the time that takes does nothing, so a double press can't start a
session and end it.

On 2026-12-21, [plan 02](02-a-dark-screen-between-sessions.md) added one
exception: a Ready screen goes black after a while, and a press lights it at
once.

On 2026-12-22, three details changed. A press creates no `Recording` while the
`Studio` has no ready `Source`, because such a session would start by itself
when the mixer comes on. The screen then says Not ready, and why. Next to the
last session, the line can have an older one in `unsaved`, when that one isn't
archived because of a fault. And `last.state` can be `empty`, for a session
without audio.

Nothing listens between sessions. There are no meters on the Ready screen,
because the recorder's pod exists only during a session.

### A session that nobody stops

Both kinds get an optional `maxDuration`, a duration such as `12h`. The
operator ends a session when that much time has passed since
`status.startedAt`, and `Capturing` then has the reason `TimeLimitReached`.
It works as `activeDeadlineSeconds` does for a `Job`: the operator doesn't
change the spec, and a session that ended stays ended.

In a `Recorder` it defaults to `12h`, and `0s` means no limit. It is long
because it is only for the night when nobody pressed the key again, and it
must never cut a real session short. A `Recording` that you write yourself
has no limit unless you set one.

## Two containers

The operator creates a `Deployment` with one pod, which has two containers:

- **`control`** is `recording-operator control`, in Go. It claims the
  keyboard, watches the API server, creates and disarms `Recording`s, and
  reads the recorder. It serves what the screen should show.
- **`screen`** is `studio-screen`, in Rust, with `iced` on Wayland. It claims
  the display and the renderer, and draws what `control` serves.

The key therefore works while the program that draws is restarting, and the
program that draws has no Kubernetes credentials. We considered one Rust
program. It would need its own watch on the API server, and the
[watches of this repository](../../../AGENTS.md) use client-go's reflector.

`control` reads the keyboard's events from the kernel's evdev nodes. The
compositor offers its clients no keyboard. The `liken` driver publishes a
laptop's built-in keyboard as a device that one claim can have. On
2026-12-21, a container with that claim, as user 1000 and without any
capability, read a press of the space bar from it on a `liken` laptop. The
press was written to the same evdev node, so no finger was involved.

`control` acts on a press and ignores the repeats that the kernel sends while
a key is held.

### Access to the API server

`control` runs with a `ServiceAccount` that the operator creates for the
`Recorder`. A `RoleBinding` gives it the `ClusterRole` `recorder-control` in
that namespace: to read `Recorder`s, `Studio`s, and `Recording`s, and to create
and patch `Recording`s. The operator has the `bind` verb for that one
`ClusterRole`, so it can't grant anything else.

RBAC can't limit a patch to one field. Someone who takes over the `control`
container can create a `Recording` in the namespace and end one. They can also
destroy audio that isn't archived yet, by discarding a session. They can't
read the audio.

### From `control` to the screen

`GET /screen` on the pod's loopback address, port 8081, is a stream of JSON
lines. The first line is the full picture, and each later line is a full
picture after a change. Examples of every state are in
`screen/testdata/`, and the tests of both programs read them.

```json
{"state": "recording", "studio": "practice-room",
 "session": {"name": "practice-2026-12-21-191502", "seconds": 83.4, "gaps": 0},
 "tracks": [{"name": "kick", "peak": -12.5}, {"name": "vocal", "peak": -48.0}],
 "last": {"state": "saved", "directory": "practice-room/2026-12-21-1740"}}
```

`message` explains `interrupted` and `unknown`, or warns about something
that will end the recording soon. A track has no `peak` when nothing is being
measured. `last.state` is `saving`, `saved`, or `failed`.

When the stream ends or is silent for 5 seconds, the screen shows Unknown. So
`control` repeats the line once a second when nothing changes.

A compositor keeps showing the last picture of a program that no longer draws,
and that picture could say Ready. So `studio-screen` ends itself when its
window has been out of date for 15 seconds, for example after the GPU's driver
hangs. The panel is dark until the container runs again.

### From the recorder to `control`

The operator writes the address of the recorder to
`Recording.status.recorderAddress`, so `control` needs no access to pods. It
reads `GET /state`, which the operator reads too, and a new stream:

`GET /levels` on the recorder has a JSON line every 50 ms, such as
`{"peaks": [-12.5, -48.0]}`. It has the highest level of each track since the
last line, in dBFS, in the order of the session's tracks. A short drum hit
between two lines still registers. Silence of digital zeros is -144.5, the
lowest level that 24 bits can represent.

Measuring must not endanger the audio: PipeWire's callback still takes no
lock, allocates nothing, and never waits for a reader.

A `NetworkPolicy` that restricts the recorder's pod has to admit the
`control` pod.

## Conditions

`ScreenReady` on the `Recorder` is true while its pod is ready. When the pod
can't be scheduled, the message has the scheduler's reason. A `Recorder`
without `spec.screen` has the reason `NoScreen`.

## How we'll prove it

The tests of `control` feed it key events from a pipe and check the
`Recording`s in the fake API server: one press, a held key, a double press, a
press during each state, and a press while the API server is away. The tests
of the screen render each example and check the picture.

On a `liken` laptop with an interface connected, we'll press the key by
writing to its evdev node, play a tone during the session, press it again,
and compare the pictures of the screen and the archived files with what
happened.

## Later

A key for a marker, a key that discards a session, MQTT and other buttons, and
the rack's touchscreens.
