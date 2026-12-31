---
name: show-the-chords
description: "Show the names of the chords that somebody plays or that a song has, such as Am or C/E, on the screen of a studio, with spec.chords.inputs of a Recorder. Covers the choice and the order of the inputs, the line of chords, the chord in the place of the tuner, the notes of a MIDI keyboard, what the chord finder knows about the next chord, its state over HTTP, another model, and turning it off. Use when somebody wants to see which chord a guitar, a piano, a synthesizer, or a song from a phone plays, when the chords of the wrong input are on the screen, when a program that finds chords should stop, or when ChordsReady is False."
---

This skill is the guide at https://liken.sh/recording/docs/guides/show-the-chords/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Show the chords

When you finish this guide, the screen names the chords that somebody plays on a guitar or a
keyboard, and those of a song from a phone.

A program, the *chord finder*, listens to the inputs that you name, and to no others. You need:

- a [`Recorder` with a screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/);
- an entry in
  [`playback`](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on)
  of the `Studio`, for the audio interface of your inputs. The chord finder plays nothing there.

**While this is on, the chord finder listens to its inputs all the time,** also when nobody
records and the screen is dark. It saves none of the sound, and only the names of the chords
leave its memory. Tell the people who use the room.

A session that a key starts also saves the
[names of its chords](https://liken.sh/recording/docs/guides/record-a-session/#the-chords-of-a-session) beside the tracks, for the
same inputs.

## 1. Choose the inputs

If a `NetworkPolicy` in the namespace denies outgoing traffic and you use `playAlong`, first
[let the chord finder reach the splitter](https://liken.sh/recording/docs/guides/install/#let-the-chord-finder-reach-the-splitter).
Then list the inputs by their names in the `Studio`:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":{"inputs":["phone","guitar"]}}}'
kubectl -n music wait recorder/practice --for=condition=ChordsReady --timeout=2m
```

A name is one of these, and the first that fits counts:

| The name of | What the chord finder hears |
| --- | --- |
| A channel | That channel |
| A group | All of its channels, as one sound |
| An instrument | Its `returns`, as one sound, or [its notes](#the-notes-of-a-midi-keyboard) |
| A backing track | Its channels, as one sound |

- **The order matters.** When several inputs have a chord at the same time, the line of chords
  shows the one of the first. So with `phone` before `guitar`, you see the chords of the song
  while you play over it. [Teaching a loop](https://liken.sh/recording/docs/guides/play-with-drums/#teach-it-by-playing-it)
  with `L` uses the same order for each half of a bar.
- **Choose inputs with chords.** Drums and a voice have none. An open microphone in a room with a
  band hears the whole band, so its chords are those of the band.
- **All inputs are on one audio interface,** as the channels of a session are.
- **A name that isn't in the `Studio`** makes `ChordsReady` `False`, and the message has the name.
  The other inputs go on.

Each input takes a little of a processor while something sounds on it. We measured this on
2026-12-31 on a laptop with one song from a phone among the inputs. One input took about 2 % of one core
and four took 4 % while the laptop had processors to spare. While other programs kept it busy, one
took 7 % and five took 17 %. The pod requests 200m, a fifth of a processor.

## 2. Read the line of chords

The line is above the rows, large enough to read while you play:

- **The lit block is the chord that you hear now.** The chord finder often needs a moment for a
  new chord, and the one of before stays lit until then. When it takes longer than a second or
  so, the lit ground goes away and the name gets small.
- **The large name after it is the next chord,** when the chord finder is sure of it. For [a song
  that is split](https://liken.sh/recording/docs/guides/play-along/#see-which-chord-comes-next), that is most of the time.
  For everything else, it can only expect what came before, so the place is mostly empty.
- **The small names before it** are the two chords that you heard last.

A name such as `A5` is a chord on A, and the chord finder can't tell major from minor. When it
isn't sure of a chord, it says nothing, in place of a wrong name. From sound, it never names a
seventh: an A minor seventh is mostly `Am`. While somebody plays one note at a time, there is no
chord.

The name of the input is at the left of the line, where the tempo of [the
clock](https://liken.sh/recording/docs/guides/play-with-drums/) is at other times. The line goes away 4 seconds after the
last sound. While the clock runs with a chord loop, the line shows your loop.

## 3. See a chord in place of a note

An input that [the tuner](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch) listens to
too shows the name of a chord where the note is. Name it in both lists:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"tuner":{"inputs":["guitar"]}}}'
```

- **One string is a note,** with its cents, after 0.2 seconds. So you can tune while the chord
  finder listens.
- **Several strings are a chord.** When you strum another chord, its name is usually there after
  about a quarter of a second, and the one of before stays until then. The first chord after a
  silence takes about 0.7 seconds. When you pick the strings one after the other, a name can take a
  second or longer, or not come at all if only one string rings at a time.
- **When a chord is over, or nobody is sure of it any more,** its name turns dim, and is gone
  after a second.

With a lot of distortion, two or three strings together make a low note of their own, and the
tuner shows that note.

## See the chords of a song in layers

With [`spec.layers`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/#the-chords-of-the-song), the chord finder
also hears each take of these inputs once more when it is over, and the page of the song shows its
chords from the start to the end. It then knows what comes after each chord and where the beats of
the click are, which it can't know while you play.

For that, its pod can read the files of the outbox. It can't change them, it has no access to the
archive, and only the names of chords leave it.

## The notes of a MIDI keyboard

The chords of an instrument come from its notes, and not from its sound, while one of the ports
in its `playedFrom` is connected and the `Recorder` has
[`live.notes`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays) or `pads`.
The notes say more: a chord from them is there at once, and with its seventh. Name the
instrument, such as `jv-2080`, because a keyboard has no name of its own in the `Studio`.

Keys count as a chord when you hold them together. The notes of a chord one after the other are
none, and neither are the drums on MIDI channel 10. Without the keyboard, the chords come from
the sound.

An augmented chord gets the name of its lowest key, because each of its three notes could be
the root: E, G#, and C are `Eaug`, and C, E, and G# are `Caug`.

An instrument without `returns` has only notes. When no input has sound, no chord finder
runs, and the message of `ChordsReady` says so.

## What the chord finder knows

It hears each input by itself, one piece of music without a break for as long as something
sounds. After 4 seconds of silence, it takes what follows for another song.

The backing track of [`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/) is special in one way, because
people can hear it some seconds after it arrives:

| You hear | The next chord |
| --- | --- |
| The split song | The program heard it some seconds before you do, so it can say what comes and when. |
| The phone itself, or any other input | The program hears it when you do. It can only expect what was played before, so there is often no next chord. |

The pod runs on the machine with the audio interface, and waits for it while the interface is off.
It has a lower priority than a session, so on a full machine it makes room for one, and
no chords are found until it has a place again. Neither a session nor a song waits for it.

It reaches the sound with a claim for a `Sink`, as
[the tuner](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#who-listens) does, and the two share the
claim. Without `chords.playback`, that is the `Sink` of the first entry in the `playback` of the
`Studio`. When the first one is on another machine than your inputs, name another:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":{"playback":"computer"}}}'
```

To see what it finds, read its state. The first command stays open:

```sh
kubectl -n music port-forward deployment/practice-chords 8080
curl -N http://localhost:8080/state
```

Each line has an entry in `inputs` for each input with sound. The chord that sounds is `now`,
the next one is `next`, and the ones before are `heard`. The backing track of `playAlong` has
none of them until the screen has told the program where the splitter is.

## Give the chord finder another model

A small neural net, a program that learned from example songs how chords sound, helps the chord
finder with a split song. Ours learned only from songs that a script makes. It needs some
seconds of what comes after a chord, so it rests for every other input, and while you hear the
phone itself. It's a part of
the program, and you don't have to set anything. If you have a better net, put it into an image, as
[its README](https://github.com/liken-sh/liken/tree/main/recording-operator/chord-ear/net) says, and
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

## Turn it off

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":null}}'
```

The operator removes the chord finder, and the sessions that you start after that save no chords. If Flux or `kubectl apply` owns the manifest, take
`chords` out of it.
