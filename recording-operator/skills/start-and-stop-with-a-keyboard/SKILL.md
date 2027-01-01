---
name: start-and-stop-with-a-keyboard
description: "Set up a Recorder, which shows on a monitor whether a studio is being recorded and starts and stops a session with the space bar, from the DeviceClass and ResourceClaimTemplate for the monitor, the GPU, and the keyboard to the first session. Use when people in the room should start a recording without kubectl, when a laptop beside the mixer should show the levels and the recording state, when somebody asks what the frame, the colors, or a label of the screen mean, when a session needs a time limit, when the monitor should show the levels and the notes of a keyboard while nobody records, when the monitor should go dark between sessions, when the monitor should show the pitch of an instrument, as a tuner for a guitar or to practice the intonation of a trumpet, when a key should mute an input of the mixer, when the pads of a MIDI keyboard should start and stop a recording or do what other keys do, or when the space bar or a pad does nothing."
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
session, and one of `screen.darkAfter`, `live`, `playAlong`, `layers`, `pads`, or
`tuner.referenceHertz` to the running screen at once. Only another
`screen.resourceClaimTemplateName` restarts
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
The screen changes to Starting, and then to Recording with a closed red
frame. **Wait for the red frame before you play.** Then press the space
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

**A closed red frame means that audio is being saved.** No other state has
one, so you can check it from across the room. The state is always written
out too.

| The screen shows | Frame | Meaning |
| --- | --- | --- |
| Ready | None | No session is active, and nothing is saved. Without [`spec.tuner`](#show-the-pitch) and [`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), nothing listens to the sound either. |
| Not ready | None | The same, but the space bar can't start a session. The screen says why and what to do. |
| Nothing, and the monitor is black | None | The same as Ready, for longer than `screen.darkAfter`. |
| Starting | None | A session is active, and no audio has been saved yet. |
| Recording | Closed and red | Audio is being saved. |
| Interrupted | None, and the header is amber | The session goes on, but nothing is being saved now. The screen says for how long, and why. |
| Stopping | Dashed red | The session has ended, and the recorder finishes its files. The room may still be recorded. The space bar does nothing until the screen shows Ready. |
| Unknown | Dashed amber | The screen can't find out whether a session is running, so act as if one is. |

A press lights a dark screen at once. Apart from that, the screen changes
when the cluster does, and not when you press the key. So if a press has no
effect, you see that, and the screen says why when it knows. A press is
never sent later: after a failure, press again.

After a press, the key does nothing for a second, and then until the
screen has the result. So a double press doesn't start a session and end
it.

### Read the header

The header has the state, the length of the session, and what the space bar
does. A fault of the whole session gets a label there:

| Label | Meaning |
| --- | --- |
| `muted, only silence is saved` | The `Source` is muted, so the session has no sound. Set its `spec.mute` to `false`. |
| `no keyboard` | No keyboard answers, so the space bar does nothing. |
| `the pads don't work` | A hit of a [pad](#hit-a-pad-in-place-of-a-key) does nothing now. The space bar works. [The pads do nothing](https://liken.sh/recording/docs/guides/troubleshoot/#the-pads-do-nothing) says how to find the cause. |
| `20 min of disk left` | The outbox has space for less than an hour of audio. |
| `notes not saved` | The session doesn't save the notes of an instrument. The foot of the screen names it. The audio is saved. |
| `0.4 s lost at 42:06` | The session lost audio, at this time of the session. After several losses, it is their total and the time of the last one. |
| `session not saved` | On Ready, [an earlier session isn't in the archive](#what-became-of-the-last-session). |

A label with an amber background is about something that you can still fix. A
loss of audio is over, so its label is amber text on black. Longer
explanations are at the foot of the screen. When they don't fit there, they are
in the place of the tuner's chart on Ready until somebody plays.

### Read the rows

Each input of the mixer has a row with its name, its level, and a wave of the
last seconds. The right edge is now. The rows are there on Ready and during a
session, and none of them moves when somebody starts to play or when a session
starts. Between sessions, they show levels only with
[`spec.live`](#show-what-somebody-plays).

- **A filled green wave** is sound that is saved. **A grey outline** is sound
  that nobody saves, which you see only with `live.levels`. During an
  interruption the screen gets no levels, so the waves stop. The tuner goes on.
- **The height** is the level. The part above -12 dBFS is pale, which means
  that the input is near its limit.
- **The number** is the highest peak in view, in dBFS. Below -40 dBFS there
  is none.
- **A bright name** means that the input had sound above -40 dBFS in the last 3
  seconds.
- **A group of inputs,** such as the microphones of a drum kit, has a row with its name
  and the level of its loudest microphone, and thin lines to a row for each microphone. A
  microphone has a number of its own only when another one is also above -40 dBFS.
- **The small print after a name** is the number of the input on the mixer, such
  as `7`, or `17·18` for a pair. Use it to find the cable of a row. When a
  synthesizer plays several parts, the name of the whole set is beside the
  number, as in `8·9 · Harbor Set`. A long name leaves room for less of it, or
  for none.
- **An amber box** through all rows is audio that the session lost.

Two inputs next to each other named `X-left` and `X-right` share one row,
which shows the louder side.

Three labels can take over the name and the level of a row:

| Label | Color | Meaning |
| --- | --- | --- |
| `clip` | Red | The input reached its limit, and the sound is distorted. Turn its gain down. The wave has a red mark at that moment. The label stays until the session ends, and for 10 seconds without a session. |
| `left silent 0:14` | Amber | One side of a pair had sound earlier and has given nothing for this long, while the other side plays. Check its cable, its phantom power, and its mute. |
| `no sound` | Amber | Somebody held a key of an instrument for two seconds, and no sound came from it. Check its volume and its cables. During a session the label stays until the sound comes, and without a session for 10 seconds after the key. This needs `live.notes`, and between sessions `live.levels` too. |

**A single input without sound has only a dim name, and never a warning.** An
unplugged cable, a muted input, and a microphone that nobody uses can all
give the same silence, so the screen can't tell them apart. **To check the
microphones, play or speak into each one and look for its name to light up.**

### What became of the last session

On Ready, the screen says what happened to the audio, beside the state or at
the foot:

| The screen says | Meaning |
| --- | --- |
| Last session saved, with a directory | Every track is verified in the archive. That stays true when you edit the markers later, also when `session.yaml` can't be written again. |
| Saving the last session | Wait. |
| A directory, and that it isn't saved yet | Something keeps the files out of the archive, such as a file server that is full or doesn't answer. The operator tries again by itself. The screen says why, and the time of the next try when it knows it. |
| A directory, and that it couldn't be saved | Only a person can fix this. The screen says why. |
| The last session was empty | The session ended before any audio was saved, so there are no files. |

The screen names a session that isn't saved by its directory in the archive,
which has the date and the time. It stays on the screen until it is saved or
you [delete it](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session), also after
newer sessions were saved. The screen then also says what became of the last
session. When the last session isn't saved, the screen explains that
one, and adds the line "An older session isn't saved either" with the
directory of the older one. When several older ones aren't saved, you see one
that only a person can fix first. [A session isn't saved](https://liken.sh/recording/docs/guides/troubleshoot/#the-screen-says-that-a-session-isnt-saved)
shows how to find its `Recording`.

### Show what somebody plays

Between sessions, the screen shows no levels and no notes unless you ask
for them. Set `spec.live`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"live":{"levels":true,"notes":true}}}'
```

**`live` captures no sound.** Without [`spec.tuner`](#show-the-pitch) and
[`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), nothing does between sessions. This is all that `live` reads, and none of it
is saved:

- **`levels`** is a number for the loudness of each channel, about 20 times
  a second. The mixer measures its own inputs and sends the numbers over
  the network. Nobody can hear anything in them. This needs a `Studio` whose
  interface is a [`Mixer`](https://liken.sh/studio/docs/guides/connect-a-mixer/).
- **`notes`** is which keys and pedals somebody plays on the keyboards of the
  `Studio`'s instruments, and which sounds the synthesizer has selected. This
  needs [`midi-operator`](https://liken.sh/midi/docs/guides/install/) and an
  [instrument](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi)
  with `playedFrom`. The screen shows the notes during a session too. When the
  session doesn't save them, the header says `notes not saved`. An example is
  a keyboard that you plugged in after the session started.

During a session, the levels come from the recorder, also without `live`.

The notes of an instrument are in rows of their own below its sound, one for
each part, and thin lines lead to them. The height of a note is its key, and its thickness is how hard
somebody struck it. The keys that are down now are bright. A thin tail is a
note that the pedal holds, and the pitch wheel bends a note. Drums are short
marks. The small print after the name of a sound is the MIDI channel of the part
and the place of the sound in the synthesizer, as in `ch 1 · PR-A 12`. A
synthesizer that plays a single patch has only the place there. With a long
name, the place is left out first.

A synthesizer with more than 4 parts has a row only for each part that something
plays: one that a keyboard played in the last 5 minutes, or the channel of a
[`Sequencer`](https://liken.sh/recording/docs/guides/play-with-drums/) that can play. When nothing plays, the first part has a
row until something does. Apart from that one, no row goes away during a session.

A session keeps the number of rows that it started with. If you choose a sound
with more parts, the last row takes the ones that are left, such as `3 more
parts`. A synthesizer that only `Sequencer`s played gets one more row when somebody
plays another part.

For the notes, the operator runs one more pod, the listener. It has a
`ResourceClaim` for each keyboard's port all the time, and so takes one
[virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables)
for each. The recorder takes another one during a session. When you unplug
the keyboard, the listener ends, and it comes back with the keyboard.
Neither has an effect on the space bar or a session.

With [a clock](https://liken.sh/recording/docs/guides/play-with-drums/), a second listener reads the notes of the
sequencers, and takes one more virtual cable for each `Sequencer`. It is a pod of its own,
so the keyboards and the pads go on when it fails or starts again. During a session, it
uses the cables of the recorder that saves these notes, so a session needs no more of
them. The notes of the sequencers stop for some seconds when a `Sequencer` comes or
goes, and when a session starts or ends. One that comes during a session has none until
the end. Meanwhile, their names are bright as long as the clock runs. When a `Sequencer`
finds no free cable, this listener ends and gives its own back. It returns when that
`Sequencer` runs.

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

**With `spec.tuner`, a pod listens to the inputs of the `Studio` all the
time, also when nobody records and the screen is dark.** This is the tuner, a pod
of its own beside the screen's. It saves none of the sound, and only the pitch leaves
its memory. Tell the people who use the room. The pod of the screen, which reads
the keyboard, can't hear anything.

The tuner hears the audio interface through PipeWire, on the machine that has it. It needs an
entry in the [`playback`](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on)
of the `Studio` on that machine, although it plays nothing. A pod can reach the PipeWire of a
machine only with a claim for a part of its audio. A claim for the interface itself would keep
every session waiting, so the tuner has one for the `Sink` of that entry.

Turn the tuner on. The screen and a session go on:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{}}}'
kubectl -n music wait recorder/practice --for=condition=TunerReady --timeout=2m
```

The tuner listens to every channel that the `Recorder` records, also to drums, a synthesizer, or
a phone. If one of them takes the tuner from the person who plays, name the inputs that you want.
A name is a channel, a group, an instrument, or a backing track of the `Studio`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{"inputs":["guitar","vocal"]}}}'
```

The tuner uses the first entry of `playback`. If that one is on another machine, or belongs to
somebody else, name another entry:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{"playback":"computer"}}}'
```

Nobody has to press a key. The tuner has its place at the top of the screen,
on Ready and during a session. It shows no note until somebody holds one for
half a second.

#### Read the tuner

- **The color** of the note's letter shows how far off the note is. A flat note
  is red, a sharp one is blue, and a note in tune is white. The further off it
  is, the deeper the color. A semitone has 100 cents, and from 22 cents on the
  color is full. It takes a moment to come, so a run of fast notes stays white.
- **The number** is how many cents the note is sharp, as in `+12`, or flat, as in
  `−12`. It is the mean of the last 0.4 seconds, so a vibrato is measured at its
  middle. A note within 2 cents is in tune and has no number. The number comes
  back when the note is more than 3 cents off.
- **The bar** under the letter is how loud you play. It is on the pages of
  [your songs](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), which have no row for your input.
  It is green while your sound is being saved, and grey when nobody saves it. The light
  mark is the highest level of the last moments. Between sessions, the bar needs
  [`live.levels`](#show-what-somebody-plays).
- **The line** shows how the pitch of your note moved in the last seconds. The
  middle of the band is the note in tune. Above it the pitch is sharp, and below
  it flat, and each place of the line has the color of its error. The band is 5
  cents wide on each side. The line is a mean, so it runs through the middle of
  a vibrato. When the note is over, its line fades within 1.5 seconds.
- **`last`** means that the note is over. The reading stays for 3 seconds, so
  you can look up after you played.

**To tune a guitar,** play one string, let the others rest, and turn the peg
until the letter is white and has no number beside it.

**To practice the intonation of a trumpet or a violin,** play a long note
with your eyes away from the screen, and listen. Then look at the line before
you stop. It shows where the note started and where it went.

**When several people play, the loudest one has the tuner,** and the screen
shows the name of that input. Another one gets it after being 3 dB louder for
a second. When the first player stops, another one gets it by holding a note
for half a second. On Ready, the screen knows who is louder only with
[`live.levels`](#show-what-somebody-plays). Without it, a player keeps the
tuner until they stop.

The names of the notes are at concert pitch. A trumpet in B flat that plays a
written C sounds a B flat, so the screen shows B♭. The notes between the
natural ones are always C♯, E♭, F♯, A♭, and B♭, whatever key you play in.

All notes follow the A above middle C, which is 440 Hz. For another pitch,
set `referenceHertz`, which applies at once:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{"referenceHertz":442}}}'
```

The tuner shows nothing for these:

- **A chord, most drums, and speech** have no single pitch that holds. The strings of a chord can
  have a low pitch together, and the tuner shows that one. The screen
  [names the chord](https://liken.sh/recording/docs/guides/show-the-chords/#3-see-a-chord-in-place-of-a-note) instead when the input is
  in `spec.chords.inputs` too.
- **A note that is very quiet, very low, or very high.** The tuner hears notes
  above -55 dBFS, from the low B of a five-string bass to the C three octaves
  above middle C.
- **The hum of the mains.** The tuner leaves out everything within 0.3 Hz of
  50, 60, 100, 120, 150, and 180 Hz, so the pitch goes away for a moment while
  you tune a string through one of them. No note in tune is that close when
  `referenceHertz` is 415, 432, 440, or 442. At some others one is, such as B1
  and B2 at 428.
- **A microphone that only hears the instrument next to it.** A channel with
  the same note as a louder channel, or an octave of it, doesn't get the tuner.
- **An input that isn't in `tuner.inputs`,** when you set that field.
- **A channel that the `Recorder` doesn't record.** `spec.channels` decides
  that.
- **All but the three loudest channels,** when many people play at once.

When the tuner can't listen, a grey sentence on the screen says why. The
space bar and a session work as before.
[The tuner shows no pitch](https://liken.sh/recording/docs/guides/troubleshoot/#the-tuner-shows-no-pitch)
helps with that.

#### Who listens

The tuner listens to its inputs whenever its pod runs and the screen reads it. The
[chord finder](https://liken.sh/recording/docs/guides/show-the-chords/) listens to the ones in `spec.chords.inputs` in the
same way. To find every one of the cluster, list their pods:

```sh
kubectl get pods -A -l 'app.kubernetes.io/component in (tuner,chords)'
```

The claim gives each pod the PipeWire of the machine, as it does for
[the splitter](https://liken.sh/recording/docs/guides/play-along/) and
[the player](https://liken.sh/recording/docs/guides/record-a-song-in-layers/). Somebody who takes over such a pod can hear
every audio interface of that machine, and play on it. The two have no token, so they can reach
nothing in the API server.

**The tuner shares the claim with the splitter, the player, the conductor, and the chord finder of
its `Recorder`.** No other pod can have the `Sink` meanwhile, also not the tuner of a second
`Recorder`. Give that one another entry of `playback`, with another `Sink`.

The tuner and the chord finder also keep the audio of their machine in use. `audio-operator` changes
the [layout or the headroom of a `Sink`](https://liken.sh/audio/docs/guides/rest/)
only when no stream runs on the machine, because the change ends every stream.
If one of them listens on the same machine, the change waits, and the condition
`LayoutApplied` of the `Sink` stays `False` with the reason `AwaitingIdle`. Then
[turn the tuner off](#turn-it-off) and
[the chord finder](https://liken.sh/recording/docs/guides/show-the-chords/) too, wait until
`LayoutApplied` is `True`, and turn them on again.

The tuner has a lower priority than a session. On a full machine, it makes room for one,
and the screen shows no pitch until the pod has a place again. While the audio interface is off,
the pod waits for it. A tuner that is slow or stops costs a session nothing.

#### Turn it off

Remove `spec.tuner`. The operator deletes the tuner's pod, and the claim when no other pod of the
`Recorder` needs it. The screen goes on:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":null}}'
```

### Mute an input of the mixer

With [`spec.layers`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), the keyboard can mute the
inputs of a [`Mixer`](https://liken.sh/studio/docs/guides/connect-a-mixer/), on Ready
and during a session:

| Key | What it does |
| --- | --- |
| `1` to `0`, and with shift | Mutes the row with that number, or ends its mute. With shift, the digits are the numbers 11 to 20. A row keeps its number while the page is open. |
| `↑` `↓` | Selects another row. |
| `M` | Mutes the selected row, or ends its mute. |
| `enter` | Goes from the live view to [your songs](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), and `esc` goes back. It does nothing during a session. |
| `/` | Shows all keys, and closes the list. |

The key presses the mute button of the mixer, so everybody stops hearing the input.
A row with several inputs, such as a drum kit that is a group of the `Studio`, is
muted as a whole. The `mute` beside its name is what the mixer reports. So it is also
right when somebody presses the button on the mixer.

**The recording doesn't change.** A muted input is saved as before, and its wave
stays green. For that, the mixer has to take the sound for USB before the mute. When
the `tap` of an input is `POST` or ends in `+M`, or when the mixer hasn't reported it,
the key does nothing, and the foot of the screen says why.
[Check the tap points](https://liken.sh/studio/docs/guides/connect-a-mixer/#5-check-the-tap-points-before-you-record)
shows where to find it. A row whose mute the mixer doesn't report has no key.
Neither has the row of a phone whose song you
[play along to](https://liken.sh/recording/docs/guides/play-along/). Its mute chooses between the phone itself
and the split song, and the key `S` changes it.

**Somebody who types on this keyboard can mute a microphone.** Nothing logs which
key it was. There is no solo here, because the solo of a mixer changes only its
headphones.

### Hear a song without its parts

With [`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), the keyboard has these keys, on
Ready and during a session. They work without `spec.layers` too:

| Key | What it does |
| --- | --- |
| `S` | Changes between the phone itself, which you hear at once, and the split song, which you hear some seconds later without the parts that are out. |
| The letter of a part, such as `G` | Takes the part out of the split song, or brings it back. |

`S` mutes the phone's channels on the mixer, or ends that mute. It does nothing to
the recording. [Play along to a song](https://liken.sh/recording/docs/guides/play-along/#the-phone-or-the-split-song)
has the details.

### Play with a click and drums

With `spec.clock`, `J` starts a beat, and drums and a click play to it. They have rows
below the sound of their synthesizer. [Play with a click and drums](https://liken.sh/recording/docs/guides/play-with-drums/) has the
keys. They work without `spec.layers` too.

### Hit a pad in place of a key

Somebody with a guitar in their hands hits a pad more easily than a key. With
`spec.pads`, the pads of a MIDI keyboard do what keys do. **A pad is a key and
nothing more:** on each page it does what its key does there, and it does nothing
when the key does nothing.

The keyboard has to be in the
[`playedFrom`](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi)
of an instrument of the `Studio`, which needs
[`midi-operator`](https://liken.sh/midi/docs/guides/install/). `port` is its `name`
there. Most pads send on channel 10. **If your synthesizer plays drums on that
channel,** first [give the pads another one](#pads-that-play-drums), such as 16, and
write it here:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"pads":{"port":"keys","channel":10}}}'
kubectl -n music wait recorder/practice --for=condition=PadsReady --timeout=2m
```

Without a list of your own, the pads are these keys. This fits a keyboard with two
rows of 4 pads that send the notes 36 to 43 from the lower left:

| Printed on the pad | Note | Key | On most pages |
| --- | --- | --- | --- |
| 1 | 36 | `esc` | Leave the song, or your songs. Nothing while Ready or a take is on the screen |
| 2 | 37 | `\` | Play another form of the drums |
| 3 | 38 | `b` | Tap the tempo |
| 4 | 39 | `]` | Play another drum pattern |
| 5 | 40 | `space` | Record, or stop |
| 6 | 41 | `enter` | Listen, or stop |
| 7 | 42 | `backspace` | Take again, or teach a chord loop |
| 8 | 43 | `j` | Start the drums, or stop them |

**The number that is printed on a pad is often not the number of its note.** `note` in
`spec.pads.keys` is always the note, and `label` is what is printed.

**The foot of the screen is a picture of the pads.** Each square lies where its pad
lies, and says what a hit does now, such as `teach loop`, with the key that does the
same at its right when there is room for it:

- **An empty outline** is a pad that does nothing now.
- **A red square** ends a recording. No other square is red.
- **The keys beside the squares** are the ones that no pad has.
- **`/` on the computer keyboard** shows the list of all keys, above a larger picture
  with the numbers that are printed on the pads.
- **Something wrong,** such as a mixer that is off, takes the place of the keys beside the
  squares, and when it's long also the lower row of squares. Those pads go on working.

The keys other than `space` are for
[songs in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), and `b` is also the bass of a
[song that you play along to](https://liken.sh/recording/docs/guides/play-along/). `j`, `[`, `]`, and `\`
are for [drums and a click](https://liken.sh/recording/docs/guides/play-with-drums/). There, `backspace` does what `l`
does, so the usual pads can
[teach a chord loop](https://liken.sh/recording/docs/guides/play-with-drums/#give-the-band-your-chords), and the
square of this pad has the `L`.

#### Find the notes of your pads

Keyboards differ, so check what yours sends. The listener knows every note. Connect to
it:

```sh
kubectl -n music port-forward deploy/practice-listener 8080
```

In another terminal, print each note when it ends, and hit your pads one after the
other. This needs [`jq`](https://jqlang.org). **A pad that is mapped already does what
its key does,** so end the session if one starts:

```sh
curl -sN localhost:8080/notes | jq --unbuffered -r '
  .ports[] | .name as $port | .channels[] | .channel as $channel |
  .notes[] | select(.[3]) |
  "port \($port)  channel \($channel)  note \(.[0])  velocity \(.[1])"'
```

```
port keys  channel 10  note 40  velocity 96
port keys  channel 10  note 41  velocity 88
```

Then write the channel and the notes that you saw. Your list replaces the default as a
whole, and a pad that isn't in it does nothing on the page:

```yaml
spec:
  pads:
    port: keys
    channel: 10
    keys:
      - { note: 48, key: space, label: "5" }
      - { note: 49, key: enter, label: "6" }
      - { note: 44, key: backspace, label: "1" }
      - { note: 45, key: left, label: "2" }
      - { note: 46, key: right, label: "3" }
    rows:
      - [48, 49, 50, 51]
      - [44, 45, 46, 47]
```

`rows` says how the pads lie, from the top and from the left, so that the picture at the
foot is the one of your keyboard. Write the notes of all pads, also of those without a key.
**The foot has room for 2 rows of 4 pads.** With more, the picture is only in the list of all
keys, and the foot names a pad beside its key, such as `pad 5`, or `note 40` for a pad without
a `label`. It does the same for a pad that isn't in `rows`.

Without `rows`, the picture has the two rows of the usual pads, with the notes 36 to 43. That's
only so when all notes in `keys` are among these. Otherwise there is no picture, and the foot
names the pads beside their keys.

[`spec.pads.keys`](https://liken.sh/recording/docs/reference/recorders/#specpadskeys) has the names of all keys.
A label has at most 4 characters, and needs the quotes when it is a number.
Several pads can have the same key. The digits have no name, so a pad can't mute a row
by its number.

What the command prints also shows these:

- **The numbers change with a button of the keyboard.** Many keyboards have banks of
  pads, and programs or presets that change the notes or the channel of the pads. Hit
  the same pad in each one. Map the notes of each bank that you use, or stay in one.
  When the pads stop working after somebody pressed such a button, look here first.
- **A pad prints nothing.** Some pads send a controller or a program change, and only
  a note counts. The editor of the keyboard's maker can usually change that.
- **A pad prints a line only on every second hit.** It is a switch, which begins its note
  with one hit and ends it with the next. Every second hit would do nothing, so
  set it to momentary in the editor.
- **A pad that you hold prints line after line.** The keyboard repeats the note, which is
  often a button named Note Repeat. Turn it off. The pads for `space`, `enter`, `esc`,
  `backspace`, `delete`, `x`, `j`, and `l` take only the first hit of such a roll, but one
  slower than 0.7 seconds a note still starts and ends recordings, and the other keys take each
  hit.
- **The piano keys have the same channel as the pads.** Then a low piano key would also
  stop a recording. Give the pads a channel of their own on the keyboard.

#### What a hit does

- **A hit counts once and at once, or never.** Holding a pad doesn't repeat it, and
  pressing harder on it does nothing. When the network is slow and a hit comes a
  second late, or after somebody pressed a key, it does nothing. Hit the pad again when the
  screen shows no effect.
- **A late hit of the pad for `space` still counts on the live view,** also after another key.
  When somebody pressed the space bar after it, the two are one press. On the other
  pages, it could end what the other key began, so it does nothing and the screen says so.
- **After a hit of the pad for `space`, wait 0.7 seconds** before you hit it again. A hit
  before that does nothing and starts the wait again, so drumming on the pad doesn't start and
  end recordings. `backspace`, `delete`, `x`, `j`, and `l` have the same rule, and so do
  `enter` and `esc`: a second hit of `enter` by accident would open a song and end the music
  of the live view. The keys of
  the computer keyboard don't have it. When the screen lost the pads for a moment, these pads
  also do nothing in the first 0.7 seconds after that, because a hit could belong to a roll
  that began before. If the header said `the pads don't work`, it says so until they work.
- **Of pads that sound within 0.05 seconds, only one counts.** A pad beside the one that you
  hit can sound along. The hardest one within the first 0.01 seconds counts, and otherwise
  the first. The pads without a key take part in this too.
- **A tempo that you tap is exact.** The time of the hit counts, and not when it reached
  the screen.
- **While somebody types a name,** the pad for `space` closes the field without saving
  the name, and does what its square says. The other pads do nothing. For 2 seconds after that, only the space
  bar works on the computer keyboard, because the next letter of the name could throw a take
  away.
- **A pad never opens a bar of the chord loop,** because you type a chord on the computer
  keyboard. So the pads for `left` and `right` work only in a song and in an open bar.
- **A pad for `b` in a song doesn't select the click,** as the key does. The layer that you
  selected stays, and the pad for `backspace` takes it again.
- **The pads with a key aren't music on the screen.** Their notes don't show there. The
  MIDI file of a session still has them.

#### Pads that play drums

The synthesizer hears the pads too. While it plays a single patch, it usually listens to
one channel, and pads on another one make no sound. With a set of several parts, such as
a Performance, a drum part often plays channel 10, the channel of most pads. Then
"record" is also a drum, which is on your recording, and whoever plays the drums on these
pads starts and stops recordings.

So use a channel for the pads that no part plays. There are two ways:

- **Change the pads.** In the settings of the keyboard or its maker's editor, let the
  pads send on a free channel, such as 16, and set `spec.pads.channel` to 16. With pad
  banks that can have different channels, change one bank only. Then that bank has the
  keys, and the other one still plays the drums on channel 10. A bank with other notes on the
  same channel isn't enough, because a drum part plays most notes.
- **Change the drum part.** In the synthesizer, give the drum part a free channel. The pads
  stay on channel 10 and are silent, and nobody plays the drums from them.

The screen shows the channel of each part as `ch 10` in the small print of its row when
[`live.notes`](#show-what-somebody-plays) is on. Afterward, hit a pad with the volume up.
You should hear nothing.

Without `live.notes`, the listener reads only the port of the pads and takes one
[virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables).
With it, the listener reads that port already, and the pads take no more. If a
`NetworkPolicy` in the namespace denies incoming traffic,
[let the screen reach the listener](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders).

**When the pads can't work, the header says `the pads don't work`** after some
seconds. The computer keyboard goes on, and the screen goes dark as usual. A pad does nothing
then, also on a dark screen, so press a key to see why. Anyone who can reach the listener's port 8080
can read the notes that somebody plays. To turn the pads off, remove `spec.pads`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"pads":null}}'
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
saved, isn't saved yet, or couldn't be saved, while the state is Unknown, and while
there is a message, such as that the mixer is off. The label `the pads don't work` doesn't
keep it lit, because a MIDI keyboard is often off between two evenings. When one of these begins,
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
second does the same as a key of an instrument, on any channel that the tuner
follows. **That includes a steady sung vowel,** so somebody who sings near an
open microphone lights the screen. Speech and noise usually don't, because they
don't hold one pitch.

With [`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/), a song that plays keeps a lit
screen on, also while you hear the phone itself. It lights a dark one only when the
tuner hears the phone and finds a held note in the song. To prevent that, name the
tuner's inputs in [`tuner.inputs`](#show-the-pitch) and leave the phone out. The letter of a part lights a dark
screen, so you see whether the part is out, and starts no recording.

While the beat of [`spec.clock`](https://liken.sh/recording/docs/guides/play-with-drums/) runs, the screen stays
on.

Sound counts from -45 dBFS on. On the levels of `spec.live`, it counts until it
falls below -55 dBFS.

A dark screen shows black pixels, and the monitor stays on. The backlight
of a laptop's panel still gives some light.

## Remove the screen

Delete `spec.screen` to keep the settings without a pod, which also ends the
listener and the splitter of [a song](https://liken.sh/recording/docs/guides/play-along/), or delete the
`Recorder`. Neither one ends a session. The `Recording`s and their files
stay.
