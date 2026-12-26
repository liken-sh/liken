---
name: start-and-stop-with-a-keyboard
description: "Set up a Recorder, which shows on a monitor whether a studio is being recorded and starts and stops a session with the space bar, from the DeviceClass and ResourceClaimTemplate for the monitor, the GPU, and the keyboard to the first session. Use when people in the room should start a recording without kubectl, when a laptop beside the mixer should show level meters and the recording state, when a session needs a time limit, when the monitor should show the levels and the notes of a keyboard while nobody records, when the monitor should go dark between sessions, when the monitor should show the pitch of an instrument, as a tuner for a guitar or to practice the intonation of a trumpet, or when the space bar does nothing."
---

This skill is the guide at https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Start and stop with a keyboard

When you finish this guide, a monitor in your studio shows whether a
session is being recorded, and the space bar starts and stops one. A
laptop beside the mixer is enough, and so is any `liken` machine with a
monitor and a keyboard.

You need:

- the operator [installed](https://liken.sh/recording/docs/guides/install/), with an outbox and an
  archive in the namespace of your `Studio`, and one
  [session](https://liken.sh/recording/docs/guides/record-a-session/) that you recorded by hand;
- a [`liken`](https://liken.sh/docs/) machine that has the monitor and the
  keyboard. It can be another one than the machine with the audio
  interface;
- [`display-operator`](https://liken.sh/display/docs/guides/install/),
  which publishes the monitor as a device.

**Anyone who can reach the keyboard can record the room and end a
session.** There is no password.

## 1. Find the keyboard

`liken` publishes a laptop's own keyboard as the device
`platform-i8042`, which is named after its controller. Look for it in the
devices of your machine:

```sh
kubectl get resourceslice <node>-liken.sh -o yaml
```

Create a `DeviceClass` that selects it. A class is for the whole cluster,
and the claim in the next step picks the machine:

```yaml
apiVersion: resource.k8s.io/v1
kind: DeviceClass
metadata:
  name: built-in-keyboard
spec:
  selectors:
    - cel:
        expression: |
          device.driver == "liken.sh" &&
          has(device.attributes["liken.sh"].driver) &&
          device.attributes["liken.sh"].driver == "i8042"
```

For a USB keyboard, compare the attributes `vendor` and `product` of its
device instead.
[Devices](https://liken.sh/docs/reference/devices/#attributes) lists the
attributes, and says why a selector checks each one with `has()` first.

While the claim has the keyboard, no other pod can claim it. The machine
itself doesn't need it.

## 2. Describe the hardware

The operator runs one pod for the screen and the key. The pod gets its
hardware from a `ResourceClaimTemplate` that you write, in the namespace
of your `Studio`. It needs three requests with exactly these names:

| Request | Device |
| --- | --- |
| `display` | The monitor |
| `render` | The GPU, which draws the picture |
| `keyboard` | The keyboard |

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: practice-screen
  namespace: music
spec:
  spec:
    devices:
      requests:
        - name: display
          exactly:
            deviceClassName: display-output
            selectors:
              - cel:
                  expression: |
                    device.attributes["display.liken.sh"].connector == "eDP-1"
            tolerations:
              - key: display.liken.sh/disconnected
                operator: Exists
                effect: NoExecute
                tolerationSeconds: 30
        - name: render
          exactly:
            deviceClassName: display-render
        - name: keyboard
          exactly:
            deviceClassName: built-in-keyboard
```

`display-operator` installs the class `display-render`. You create
`display-output` yourself, as
[its install guide](https://liken.sh/display/docs/guides/install/#2-the-device-classes)
shows. `eDP-1` is usually the panel of a laptop.
[Pick the screen](https://liken.sh/display/docs/guides/claim/#1-pick-the-screen)
shows how to select another monitor. All three devices have to be on one
machine, and the scheduler finds a machine that has them.

`display-operator` taints every monitor of the machine while it restarts
the compositor. With the toleration, the pod keeps running for 30 seconds
after that, so the space bar keeps working during a short restart. A
running session goes on in any case, because the recorder has a pod of its
own.

## 3. Let the screen reach the recorder

The pod reads the state and the levels from the recorder's pod, on TCP
port 8080. If a `NetworkPolicy` in the namespace denies incoming traffic,
allow it as
[Let the operator reach the recorders](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders)
shows. Without the connection, the screen shows Unknown during a session.

## 4. Create the `Recorder`

A `Recorder` has the settings that every session repeats. They mean the
same as in a `Recording`:

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recorder
metadata:
  name: practice
  namespace: music
spec:
  studio: practice-room
  channels:
    include: [drums, vocal]
    exclude: [snare]
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
  maxDuration: 12h
  screen:
    resourceClaimTemplateName: practice-screen
    darkAfter: 10m
```

`maxDuration` is for the day when nobody presses the key again. When a
session has lasted that long, the operator ends it and archives it.
Choose more than your longest session. Without the field, the limit is
`12h`, and `0s` means no limit.

`screen.darkAfter` is how long the monitor shows Ready before it
[goes dark](#when-the-screen-goes-dark). Without the field, that is `10m`,
and `0s` means never.

You can edit every field but `studio`. An edit applies to the next
session, and one of `screen.darkAfter`, `live`, or `tuner.referenceHertz` to
the running screen at once. Only another
`screen.resourceClaimTemplateName`, and adding or removing `tuner`, restart
the pod. For another `Studio`, create another `Recorder`.

Check that the screen runs:

```sh
kubectl -n music wait recorder/practice --for=condition=ScreenReady --timeout=2m
kubectl -n music get recorder practice
```

```
NAME       STUDIO          SCREEN   REASON   AGE
practice   practice-room   True     Ready    40s
```

If `SCREEN` isn't `True`, see
[The screen isn't ready](https://liken.sh/recording/docs/guides/troubleshoot/#the-screen-isnt-ready).

## 5. Record

The monitor shows Ready and the names of the tracks, or it is dark because
nothing has happened for a while. Press the space bar in both cases.
The screen changes to Starting, and then to Recording with a thick red
border. **Wait for the red border before you play.** Then press the space
bar again to stop.

If the monitor shows Not ready, the space bar can't start a session. The
screen says why. Most often the mixer is off, so turn it on and wait until the
screen shows Ready. A press before that starts nothing, also not later.

The press creates a `Recording` named after the `Recorder` and the time,
which is like any other `Recording`:

```sh
kubectl -n music get recordings
```

```
NAME                         STUDIO          PHASE      CAPTURING   REASON     GAPS   STARTED   ARCHIVED
practice-2026-12-21-191502   practice-room   Finished   False       Disarmed   0      9m        True
```

The screen shows any session of the `Studio`, whoever started it, and the
space bar ends it. If you start one with `kubectl`, the people in the room
see it too.

| The screen shows | Meaning |
| --- | --- |
| Ready | No session is active, and nothing is saved. Without [`spec.tuner`](#show-the-pitch), nothing listens to the sound either. |
| Not ready | The same, but the space bar can't start a session. The screen says why and what to do. |
| Nothing, and the monitor is black | The same as Ready, for longer than `screen.darkAfter`. |
| Starting | A session is active, and no audio has been saved yet. |
| Recording | Audio is being saved. Each track has a level meter. |
| Interrupted | The session goes on, but nothing is being saved now. The screen says why. |
| Stopping | The session has ended, and the recorder finishes its files. The space bar does nothing until the screen shows Ready. |
| Unknown | The screen can't find out whether a session is running, so act as if one is. |

A press lights a dark screen at once. Apart from that, the screen changes
when the cluster does, and not when you press the key. So if a press has no
effect, you see that, and the screen says why when it knows. A press is
never sent later: after a failure, press again.

After a press, the key does nothing for a second, and then until the
screen has the result. So a double press doesn't start a session and end
it.

**Use the meters to check the microphones.** A track that shows no level
while somebody plays has an unplugged cable or a muted input.

### What became of the last session

Below Ready, the screen says what happened to the audio:

| The screen says | Meaning |
| --- | --- |
| Last session saved, with a directory | Every track is verified in the archive. That stays true when you edit the markers later, also when `session.yaml` can't be written again. |
| Saving the last session to the archive | Wait. |
| The session isn't saved yet | Something keeps the files out of the archive, such as a file server that is full or doesn't answer. The operator tries again by itself. The screen says why, and the time of the next try when it knows it. |
| The session needs help | Only a person can fix this. The screen says why. |
| The last session has no audio | The session ended before any audio was saved, so there are no files. |

The screen names a session that isn't saved by its directory in the archive,
which has the date and the time. It stays on the screen until it is saved or
you [delete it](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session), also after
newer sessions were saved. The bottom right corner then says what became of
the last session. When the last session isn't saved, the screen explains that
one, and adds the line "An older session isn't saved either" with the
directory of the older one. When several older ones aren't saved, you see one
that needs help first. [A session isn't saved](https://liken.sh/recording/docs/guides/troubleshoot/#the-screen-says-that-a-session-isnt-saved)
shows how to find its `Recording`.

### Show what somebody plays

Between sessions, the screen shows no levels and no notes unless you ask
for them. Set `spec.live`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"live":{"levels":true,"notes":true}}}'
```

**`live` captures no sound.** Without [`spec.tuner`](#show-the-pitch),
nothing does between sessions. This is all that `live` reads, and none of it
is saved:

- **`levels`** is a number for the loudness of each channel, about 20 times
  a second. The mixer measures its own inputs and sends the numbers over
  the network. Nobody can hear anything in them. This needs a `Studio` whose
  interface is a [`Mixer`](https://liken.sh/studio/docs/guides/connect-a-mixer/).
- **`notes`** is which keys and pedals somebody plays on the keyboards of the
  `Studio`'s instruments, and which sounds the synthesizer has selected. This
  needs [`midi-operator`](https://liken.sh/midi/docs/guides/install/) and an
  [instrument](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi)
  with `playedFrom`. The screen shows the notes during a session too. Notes
  that the session doesn't save then look like the notes before a session.
  An example is a keyboard that you plugged in after the session started.

During a session, the levels come from the recorder, also without `live`.

For the notes, the operator runs one more pod, the listener. It has a
`ResourceClaim` for each keyboard's port all the time, and so takes one
[virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables)
for each. The recorder takes another one during a session. When you unplug
the keyboard, the listener ends, and it comes back with the keyboard.
Neither has an effect on the space bar or a session.

The condition `LiveReady` says whether the screen can show all of it:

```sh
kubectl -n music wait recorder/practice --for=condition=LiveReady --timeout=2m
```

If a `NetworkPolicy` in the namespace denies incoming traffic,
[let the screen reach the listener](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders).
One that denies outgoing traffic has to let the screen's pod reach the
mixer on UDP port 10024.

Anyone who can reach the listener's port 8080 can read the notes that
somebody plays now. To stop all of this, remove `spec.live`.

### Show the pitch

The screen can also show which note somebody plays and how well in tune it
is.

**With `spec.tuner`, the pod of the screen listens to the microphones of the
`Studio` all the time, also when nobody records and the screen is dark.** It
saves none of the sound, and only the pitch leaves the pod's memory. Tell the
people who use the room. Without `spec.tuner`, the pod can't hear anything.

You need
[`audio-operator` with `audio-api`](https://liken.sh/audio/docs/guides/install/),
which its base installs. If a `NetworkPolicy` in the namespace denies outgoing
traffic, first
[let the screen reach `audio-api`](https://liken.sh/recording/docs/guides/install/#let-the-tuner-reach-audio-api).
Then turn the tuner on between two sessions. That restarts the pod of the
screen, and the space bar doesn't work during the restart:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{}}}'
kubectl -n music wait recorder/practice --for=condition=TunerReady --timeout=2m
```

Nobody has to press a key. When somebody plays one note at a time, the row of
their channel shows it, on Ready and during a session:

- the name of the note now;
- how many cents it is flat or sharp. A semitone has 100 cents;
- a trace of the pitch through the last seconds, against the line of the
  note. A vibrato and a slow drift are visible in it.

**To tune a guitar,** play one string, let the others rest, and turn the peg
until the trace is on the line.

**To practice the intonation of a trumpet or a violin,** play a long note
with your eyes away from the screen, and listen. Then look at the trace, which
shows where the note started and where it went.

The names of the notes are at concert pitch. A trumpet in B flat that plays a
written C sounds a B flat, so the screen shows A♯, which is the same note.

All notes follow the A above middle C, which is 440 Hz. For another pitch,
set `referenceHertz`, which applies at once:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{"referenceHertz":442}}}'
```

Some channels show no pitch:

- **A chord, most drums, and speech** have no single pitch.
- **A microphone that only hears the instrument next to it.** A channel with
  the same note as a louder channel, or an octave of it, shows nothing.
- **The returns of an instrument in the `Studio`** that plays over MIDI. The
  screen knows its notes, and shows them with [`live.notes`](#show-what-somebody-plays).
- **A channel that the `Recorder` doesn't record.** `spec.channels` decides
  that.
- **All but the three loudest channels,** when many people play.

When the tuner can't listen, one line at the foot of the screen says why. The
space bar and a session work as before.
[The tuner shows no pitch](https://liken.sh/recording/docs/guides/troubleshoot/#the-tuner-shows-no-pitch)
helps with that.

#### Who listens

The tuner takes one of the taps of the machine that has the audio interface,
all the time. `audio-operator` allows 4
for each machine, and others that listen through `audio-api` share them. If
you need more, set `CAPTURE_TAPS` of the `DaemonSet` `audio-capture`.

`audio-api` posts an `Event` with the reason `Captured` on the `Source` each
time the tuner connects. It names the `ServiceAccount` of the screen, such as
`system:serviceaccount:music:practice-screen`. Kubernetes deletes an `Event`
after an hour, so a tuner that has listened for longer has none. To find every
screen that may listen, read the binding:

```sh
kubectl get clusterrolebinding recorder-tuner -o yaml
```

The operator lets the screen hear the `Source`s of its `Studio`. All screens
with a tuner share one `ClusterRole`, so somebody who takes over the pod of
one can hear the `Source`s of every `Recorder` with a tuner, and no others.

#### Turn it off

Remove `spec.tuner`. The pod of the screen starts again without the access to
the sound:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":null}}'
```

### When the screen goes dark

After 10 minutes of Ready with nothing else to say, the whole screen
becomes black. Set another time with `spec.screen.darkAfter`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"screen":{"darkAfter":"1h"}}}'
```

**The space bar does the same on a dark screen as on a lit one: one press
starts a recording.** No key only wakes the screen. If you only
wanted to see the screen, press the space bar again when it shows Starting
or Recording. That leaves a short `Recording`, which you can
[delete](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session).

The screen stays lit while a session is active, while a session is being
saved, isn't saved yet, or needs help, while the state is Unknown, and while
there is a message, such as that the mixer is off. When one of these begins,
a dark screen lights up, whoever started the session. The time starts again
from the beginning when the last of them is over, and also when the pod
starts again.

With [`spec.live`](#show-what-somebody-plays), somebody who plays doesn't
have to touch the screen:

- A key of an instrument, or sound on one of its channels, lights a dark
  screen and starts the time again. It starts no recording.
- Sound on any other channel only keeps a lit screen on. A voice or a
  passing truck in an open microphone doesn't light a dark one.

With [`spec.tuner`](#show-the-pitch), a note that somebody holds for half a
second does the same as a key of an instrument, on any channel that shows a
pitch. Speech and noise don't.

Sound counts from -45 dBFS on, until it falls below -55 dBFS.

A dark screen shows black pixels, and the monitor stays on. The backlight
of a laptop's panel still gives some light.

## Remove the screen

Delete `spec.screen` to keep the settings without a pod, which also ends the
listener, or delete the
`Recorder`. Neither one ends a session. The `Recording`s and their files
stay.
