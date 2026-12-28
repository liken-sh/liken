---
name: play-along
description: "Take the vocals, the guitar, or another part out of a song that plays from a phone, so that somebody in the room can play or sing it, with spec.playAlong of a Recorder and a letter on the keyboard for each part. Covers the backing track of the Studio, the two switches and the mute on the mixer, the model that splits the song, the delay, what a session saves, another model, and turning it off. Use when somebody wants to play along to a song, practice a part over a record, make a karaoke version of a song live, or mute the guitar or the drums of a song, when nobody hears the song or it is heard twice, or when PlayAlongReady is False."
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
nothing.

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

**While this is on, a program listens to the channels of the phone all the
time,** also when nobody records and the screen is dark. It saves nothing, and
it uses no other channel. Tell the people who use the room.

## 1. Name the backing track

Add the phone's channels and the two channels on which the song comes back to
the `Studio`, as
[Add a backing track](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-a-backing-track)
shows. This guide uses its example, a backing track with the name `phone`. Then
wait until the `Studio` has found the return:

```sh
kubectl -n music wait studio/practice-room --for=condition=BackingTracksReady --timeout=1m
```

## 2. Set the mixer

You make three settings on the mixer, because no operator changes the mix:

1. **Switch both return channels to USB.** In the example, these are the inputs
   15 and 16. An input that still listens to its jack plays nothing of the song.
2. **Mute the phone's own channels.** Otherwise everybody hears the song twice,
   some seconds apart.
3. **Check that the USB tap of the phone's channels is before the mute.**
   Otherwise the mute also silences what the program hears.

[Set the mixer](https://liken.sh/studio/docs/guides/describe-the-wiring/#set-the-mixer)
has the steps for an X Air mixer. To hear the plain song without any of this,
unmute the phone's channels.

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

Start a song on the phone. The screen shows the parts under the row of the
phone when the `Recorder` records its channels, which it does if
`spec.channels` selects them or selects nothing. The keys work in either case.

Press the letter of a part to take it out, and press it again to bring it back:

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
splitter does. A letter never starts or ends one. The letters do nothing while
the splitter doesn't answer.

`kubectl` can choose the parts too:

```sh
kubectl -n music patch recorder practice --type=merge --field-manager=recording-operator-keys -p '{"spec":{"playAlong":{"without":["vocals","guitar"]}}}'
```

With `--field-manager`, the change counts as one of the keys. Without it, Flux
takes over what `kubectl` wrote and removes `without` at its next reconcile. The
names are in `status.playAlong.parts` of the `Recorder`.

### The delay

The model needs some seconds of a song before it can split it. The song comes
out of the speakers about 6 or 7 seconds after the phone starts it, and all of
its parts are together. You play to what you hear, so the delay doesn't matter
while you play. It matters at the phone: when you stop or skip a song there, the
old one goes on for the same time.

The screen says what happens to the song:

| The line of the parts says | Meaning |
| --- | --- |
| Nothing | The song plays, or the phone is silent. |
| `not ready for a song yet` | The splitter is starting. |
| `you'll hear it in 7` | The song has started on the phone, and you hear it soon. |
| `catching up` | The machine was too slow for a moment, and the song goes on when it can. If this happens often, another program needs the processors. |
| A sentence in amber | Something is wrong, and it says what. Often nobody hears the song. If the splitter doesn't answer the screen, the whole song can play, and the keys do nothing. |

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

The tuner leaves the channels of every backing track out, also while
`playAlong` is off.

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

Remove `playAlong`. The operator removes the splitter, and nothing listens to the
phone:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"playAlong":null}}'
```

If Flux or `kubectl apply` owns the manifest, take `playAlong` out of it. The
field `without` can stay behind in the `Recorder`, and has no effect alone.

Then unmute the phone's channels on the mixer, or you don't hear the song at all.

## Record your own song

To play over your own music, [record a song in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/).
It can use the same return channels of the mixer.
