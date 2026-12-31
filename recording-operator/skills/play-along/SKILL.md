---
name: play-along
description: "Take the vocals, the guitar, or another part out of a song that plays from a phone, so that somebody in the room can play or sing it, with spec.playAlong of a Recorder and a letter on the keyboard for each part. Covers the backing track and the playback of the Studio, the settings on the mixer, the key S that changes between the phone itself and the split song, the model that splits the song, the delay, what a session saves, the program that finds the chords of the song, another model, and turning it off. Use when somebody wants to play along to a song, practice a part over a record, make a karaoke version of a song live, or mute the guitar or the drums of a song, when somebody wants to know the chords of a song or stop a program that finds them, when a song from the phone is heard too late or not at all, or when PlayAlongReady is False."
---

This skill is the guide at https://liken.sh/recording/docs/guides/play-along/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Play along to a song

When you finish this guide, somebody can play a song on a phone that is plugged
into the mixer, take the guitar out of it with one key, and play the guitar
themselves.

A program splits the song into its parts while it plays: vocals, guitar, drums,
bass, piano, and the rest. It adds the parts that you want together again, and
sends the result back to the mixer. That takes some seconds, so the song that
you hear starts later than the phone does. Any song works, and the phone needs
nothing. Another key changes between this and the phone itself, which you hear at
once.

You need:

- a [`Recorder` with a screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/).
  Its keyboard has the keys, and its pod tells the splitter which parts to
  leave out;
- a mixer with USB playback that is a
  [`Mixer`](https://liken.sh/studio/docs/guides/connect-a-mixer/), and a phone
  or a computer on one or two of its channels;
- on the machine that has the mixer, 6 processors to spare while a song plays,
  and 2.5 GiB of memory that no other pod requests. The pod can't use more than
  6 processors, and it gives way to a session that records at the same time;
- Kubernetes 1.36 or newer, because the model is an
  [image volume](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/);
- `audio-operator` with a `DeviceClass` for playback, which
  [its install guide](https://liken.sh/audio/docs/guides/install/) calls
  `audio-sink`.

**While this is on, two programs listen to the channels of the phone all the
time,** also when nobody records and the screen is dark: the splitter, and the
[chord finder](#the-chord-finder), which you can turn off. They save nothing, and
use no other channel. Tell the people who use the room.

## 1. Name the backing track

Add three things to the `Studio`:

- the phone's channels in `sources`;
- the two USB channels on which the song comes back in
  [`playback`](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on).
  If you [record songs in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), use the
  same entry;
- a [backing track](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-a-backing-track)
  with both.

This guide uses the example of those pages, in which the phone is the backing
track `phone`, and the song comes back on the playback `computer`. Then wait until
the `Studio` has found everything:

```sh
kubectl -n music wait studio/practice-room --for=condition=PlaybackReady --timeout=1m
kubectl -n music wait studio/practice-room --for=condition=BackingTracksReady --timeout=1m
```

## 2. Set the mixer

You make these settings once, because no operator changes the routing of a mixer:

1. **Switch both channels of the playback to USB,** and turn their faders up. In the
   example, these are the inputs 15 and 16. An input that still listens to its jack
   plays nothing of the song. [Set the
   mixer](https://liken.sh/studio/docs/guides/describe-the-wiring/#set-the-mixer)
   has the steps for an X Air mixer.
2. **Turn the faders of the phone's channels up** as loud as the playback, so that
   the song is as loud either way.
3. **Check that the USB tap of the phone's channels is before the mute.** Otherwise
   the mute also silences what the program hears, and the key `S` refuses to mute
   them. [Check the tap
   points](https://liken.sh/studio/docs/guides/connect-a-mixer/#5-check-the-tap-points-before-you-record)
   shows where to find it.

You don't mute the phone yourself. The key `S` does that.

## 3. Turn it on

Add `playAlong` to the `Recorder`:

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
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
  screen:
    resourceClaimTemplateName: practice-screen
  playAlong:
    backingTrack: phone
    model:
      image: ghcr.io/liken-sh/htdemucs-6s:6s.20260521-1
```

**Leave `without` out of a manifest that Flux or `kubectl apply` owns.** The
keys write their choice there. An apply that has the field too takes that choice
back each time.

The model's image is about 260 MB, so the first start takes a while. Wait for
it:

```sh
kubectl -n music wait recorder/practice --for=condition=PlayAlongReady --timeout=10m
```

If it doesn't become `True`, the message says what is missing.
[The parts of a song don't work](https://liken.sh/recording/docs/guides/troubleshoot/#the-parts-of-a-song-dont-work)
has every reason. Read the message also when it is `True`, because it ends with
the warnings of the `Studio` about the mixer:

```sh
kubectl -n music get recorder practice -o jsonpath='{.status.conditions[?(@.type=="PlayAlongReady")].message}{"\n"}'
```

If a `NetworkPolicy` in the namespace denies incoming traffic,
[let the operator and the screen reach the splitter](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-splitter).

## 4. Play

Start a song on the phone. You hear it at once, from the phone itself. The mixer
doesn't mute the phone now, so the splitter rests, and the row of the phone says
`direct`.

**Press `S` to hear the song without its parts.** The key mutes the phone's channels
on the mixer. Some seconds later, the splitter plays the song on from the place where
it was. Press `S` again to go back to the phone. The foot of the screen says what the key does
next: `split` or `direct`.

The screen shows the parts under the row of the
phone when the `Recorder` records its channels, which it does if
`spec.channels` selects them or selects nothing. The keys work in either case.

While the song is split, press the letter of a part to take it out, and press it
again to bring it back:

| Key | Part |
| --- | --- |
| `V` | Vocals |
| `G` | Guitar |
| `D` | Drums |
| `B` | Bass |
| `P` | Piano |
| `O` | Everything else |

A part that is out is dim and struck through on the screen, as soon as the
splitter leaves it out. You hear the change within a moment, also in the middle
of a song. You can take out several parts, and the choice stays for the next
song.

The letters come from the model, so another model can have others. A key is a
place on the keyboard. On a keyboard with another layout than the US one, it is
the key at the place where a US keyboard has the letter.

**The space bar works as before.** It starts and ends a session, whatever the
splitter does. No other key starts or ends one. The letters of the parts do nothing
in `direct`, and while the splitter doesn't answer.

`kubectl` can choose the parts too:

```sh
kubectl -n music patch recorder practice --type=merge --field-manager=recording-operator-keys -p '{"spec":{"playAlong":{"without":["vocals","guitar"]}}}'
```

With `--field-manager`, the change counts as one of the keys. Without it, Flux
takes over what `kubectl` wrote and removes `without` at its next reconcile. The
names are in `status.playAlong.parts` of the `Recorder`.

### See which chord comes next

The [chord finder](#the-chord-finder) names the chords of the song. They are on a line above the
rows, large enough to read while you play:

- **The lit block is the chord that you hear now.** In `direct`, the chord finder often needs
  a moment for a new chord, and the one of before stays lit until then. When it takes longer
  than a second or so, the lit ground goes away and the name gets small.
- **The large name after it is the next chord.** While the song is split, it's there most of
  the time. In `direct`, its place is mostly empty. The first chord of a split song is there
  some seconds before the song begins, so that you can come in with it.
- **The thin line at the lower edge of the lit block says when.** It grows from the left, and
  the chord changes at about the time when it reaches the right end.
- **The small names before it** are the two chords that you heard last.

A name such as `A5` is a chord on A, and the chord finder can't tell major from minor.

`from the phone` is at the left of the line, where the tempo of [the
clock](https://liken.sh/recording/docs/guides/play-with-drums/) is at other times. The line goes away 4 seconds after the
last sound of the song. Chords that you play yourself aren't on it. While the clock runs with a
chord loop, the line shows your loop, and not the song.

### The phone or the split song

The mute of the phone's channels on the mixer is the only switch between the two:

| The phone's channels | What you hear |
| --- | --- |
| Open | The phone itself, at once and with all of its parts. The splitter plays nothing, and the model doesn't run. |
| Muted | The song from the splitter, some seconds later, without the parts that are out. |

So you hear the song only once, whoever changes the mute: the key, the app of the
mixer, or [`kubectl`](https://liken.sh/studio/docs/guides/mute-an-input/). If only one
of the two channels is muted, you still hear the phone, and `S` mutes both.

On the way to the split song, `S` also ends the mute of the inputs that take the
playback's channels. It never mutes them, because the layers of a song and the click
are there too. If the mixer mutes them while the song is split, the screen says so,
as in `You can't hear the song because computer is muted at the mixer`.

The screen has no key `S` until the `Mixer` reports the mutes of the phone's
channels. The splitter keeps its mode until then, and one that has just started
splits the song.

### The delay

The model needs some seconds of a song before it can split it. The song comes
out of the speakers about 6 or 7 seconds after the phone starts it, and all of
its parts are together. In `direct`, there is no delay. You play to what you hear, so
the delay doesn't matter while you play. It matters at the phone: when you stop or skip a song there, the
old one goes on for the same time.

The screen says what happens to the song:

| The line of the parts says | Meaning |
| --- | --- |
| Nothing | The song plays, or the phone is silent. |
| `not ready for a song yet` | The splitter is starting. |
| `you'll hear it in 7` | The song has started on the phone, and you hear it soon. |
| `catching up` | The machine was too slow for a moment, and the song goes on when it can. If this happens often, another program needs the processors. |
| `The splitter isn't responding` | The whole song can still play, and the keys do nothing. |
| `Can't play the song`, with a reason | You don't hear the song until that is fixed. |

While you hear the phone itself, the word `direct` is in the row of the phone, and
the line of the parts is dim. It still shows which ones are out when the song is
split again.

### What a split song sounds like

The model guesses which sound belongs to which instrument. A part that is out
can leave a faint trace, and the others can sound a little hollow. Vocals, drums,
and bass are the cleanest. Two guitars are one part, so you can't keep one of
them.

## What a session saves

A session records the channels in `spec.channels`, as without `playAlong`. If
the phone's channels are among them, their tracks have the whole song as it came
in, some seconds before you heard it. So a track of the phone isn't in time with
your playing.

A session that somebody starts with the space bar saves the song a second time,
as it was heard: the whole song, and each part in files of its own. They are in
the directory `play-along` beside the tracks, and in time with them, so you can
put any part back in a mix later. Its `session.yaml` says which parts were out,
and when. A choice that lasted less than 2 seconds isn't in it, so it doesn't
show what somebody typed on that keyboard. A fault of these files never costs a track of the session. The
condition `PlayAlongCaptured` of the `Recording` says whether they are being
saved, and the wave of the song on the screen is green while they are.

While you hear the phone itself, there is nothing to split. The session still has
all of these files, with silence for that time, so they stay in time with the tracks.
Its `session.yaml` still lists the parts that were out by their keys, although you
heard all of them, and doesn't say that you heard the phone. **To keep a song that you
hear directly, record the phone's own channels** in `spec.channels`. The screen shows
their wave then, and it is green while they are saved.

The tuner leaves the channels of every backing track out, also while
`playAlong` is off.

## The chord finder

A program of its own hears the song from the phone and finds which chord sounds now, which
one is next, and roughly when. The operator runs it for each `Recorder` with `playAlong`.
The condition `ChordsReady` says whether it runs and may listen:

```sh
kubectl -n music wait recorder/practice --for=condition=ChordsReady --timeout=2m
```

It gets the song through
[`audio-api`](https://liken.sh/audio/docs/guides/install/), which is part of
`audio-operator`, and takes one of the
[taps](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#who-listens) of the machine for that.
If a `NetworkPolicy` in the namespace denies traffic,
[let the chord finder reach `audio-api` and the splitter](https://liken.sh/recording/docs/guides/install/#let-the-chord-finder-reach-audio-api-and-the-splitter).

What it knows depends on what you hear:

| You hear | The next chord |
| --- | --- |
| The split song | The program heard it some seconds before you do, so it can say what comes and when. |
| The phone itself | The program hears the song when you do. It can only expect what the song did before, so there is often no next chord. |

It hears one song without a break for as long as the phone plays. After 4 seconds of silence
on the phone, it takes what follows for another song. When you press `S` in the middle of a
song, it goes on with what you hear then.

The pod has a lower priority than a session, so on a full machine it makes room for one, and
no chords are found until it has a place again. Neither a session nor the song waits for it.
To see what it finds, read its state. The first command stays open:

```sh
kubectl -n music port-forward deployment/practice-chords 8080
curl -N http://localhost:8080/state
```

Each line has the chord that sounds as `now`, the next one as `next`, and the ones before as
`heard`. They are absent until the screen has told the program where the splitter is.

To turn it off and keep everything else, set `chords.off`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":{"off":true}}}'
```

### Give the chord finder another model

A small neural net, a program that learned from example songs how chords sound, helps the chord
finder with the split song. Ours learned only from songs that a script makes. It needs some
seconds of what comes after a chord, so it rests while you hear the phone itself. It's a part of
the program, and you don't have to set anything. If you have a better net, put it into an image, as
[`chordnet`](https://github.com/liken-sh/liken/tree/main/recording-operator/chordnet) says, and
set the name of the image:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":{"model":{"image":"registry.example.com/chords:1"}}}}'
```

The chord finder restarts, and the message of `ChordsReady` ends with the name of the model:

```sh
kubectl -n music get recorder practice -o jsonpath='{.status.conditions[?(@.type=="ChordsReady")].message}'
```

- **When it can't use the files,** it takes its own net, and the message says what is wrong
  with them.
- **When the image can't be pulled,** the pod doesn't start, and there are no chords at all.
  `ChordsReady` is then `False` with the reason `ContainerWaiting`. Correct the name, or take
  `chords.model` away.
- **When chords are missing, or on a slow machine,** look at the log after a song. It says in how
  much of the song no chord sounded, with the 4 seconds of silence at its end. It also says how
  much of the song's time the chord finder worked, and how long an answer of the net took. The net answers once a
  second. The splitter and a session go first when the processor is busy.

```sh
kubectl -n music logs deployment/practice-chords
```

## Use another model

`model.image` is an image that has only files: the weights as ONNX, and
`model.json`, which names the parts and their keys.
[The splitter's README](https://github.com/liken-sh/liken/tree/main/recording-operator/splitter#the-model)
says what a model takes and gives, and how to make one load fast, and
[`htdemucs`](https://github.com/liken-sh/liken/tree/main/htdemucs) is an example.
Set the name of your image:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"playAlong":{"model":{"image":"registry.example.com/my-model:1"}}}}'
```

The splitter restarts, and the song stops until the new model is loaded. A part
in `without` that the new model doesn't have is ignored, and the message of
`PlayAlongReady` names it.

## Turn it off

Remove `playAlong`. The operator removes the splitter and the chord finder, and nothing
listens to the phone:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"playAlong":null}}'
```

If Flux or `kubectl apply` owns the manifest, take `playAlong` out of it. The
field `without` can stay behind in the `Recorder`, and has no effect alone.

If the mixer still mutes the phone's channels, unmute them, or you don't hear the song
at all. Pressing `S` before you remove `playAlong` does the same.

## Record your own song

To play over your own music, [record a song in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/).
It can use the same playback.
