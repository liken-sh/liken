---
name: play-a-midi-file
description: "Play any .mid or .midi file, from the internet or a DAW, on a synthesizer in time with a MidiClock, beside drums, a bass, and people who play: put the files into a ConfigMap, a volume claim, or a git repository, declare a Sequencer with midi-operator-file-player and spec.files, choose a file, and add more while it runs. Use when somebody wants a backing track, a riff, or a whole song from a MIDI file, or when a file is missing from the list, silent, or in another meter than the clock."
---

This skill is the guide at https://liken.sh/midi/docs/guides/play-a-midi-file/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Play a MIDI file

Find a MIDI file, drop it in, and play along with it. The file player is a
[sequencer](https://liken.sh/midi/docs/guides/run-a-sequencer/) as the drums and the bass are: it follows
the same clock, and each file is one of its patterns.

You need a [`MidiClock`](https://liken.sh/midi/docs/guides/share-a-beat/) and a synthesizer on one machine,
here `band` and `rack`, and a
[free virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables).

## 1. Put a file into the cluster

```sh
kubectl -n music create configmap songs --from-file=ode-to-joy.mid
```

A key of a `ConfigMap` can only have letters without accents, digits, dots, hyphens, and
underscores, and `kubectl` refuses any other name. So give such a file a new name:

```sh
kubectl -n music create configmap songs --from-file=fur-elise.mid="Für Elise (v2).mid"
```

## 2. Declare the player

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: song
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-file-player:<version>
  clock: band
  plays:
    synthesizer: rack
    channel: 5
  files:
    configMap:
      name: songs
```

Choose a channel that nobody else plays, and
[select a patch](https://liken.sh/midi/docs/guides/connect-a-synthesizer/#select-a-patch) for it. A piano is a
good first one, because it can play every part of a song. The file never changes your
sounds.

## 3. Play it

Start the clock, and the song begins with its first note in bar 1. With several files, the
first one in the clock's meter plays until you choose, and its name is in the row. Files that
have nothing for this channel are at the end of the list. On the
[live view](https://liken.sh/recording/docs/guides/play-with-drums/) of `recording-operator`,
that's `J`. Select the row `song` there, and `[` and `]` go through your files. With
`kubectl`:

```
$ kubectl -n music get sequencer song -o jsonpath='{range .status.patterns[*]}{.name}{"\t"}{.beats}/{.unit}{"\t"}{.quarterNotesPerMinute}{"\n"}{end}'
ode-to-joy	4/4	108
$ kubectl -n music patch sequencer song --type merge -p '{"spec":{"pattern":"ode-to-joy"}}'
```

The last column is the tempo that the file was written for. Set your clock to it, or play
the song slower to practice.

## What you hear

- **All of the song but its drums,** with your one sound. Your own drums play beside it. To
  hear the drums of the file instead, declare a second `Sequencer` with the same `files`
  on channel 10. Both have the same patterns, so `[` and `]` change them together.
- **A file of drums plays only on channel 10,** and a piano piece only on the others. Some DAWs export
  drums on another channel. Put the word `drums` into the name of such a file, or into its folder.
- **A march or a rag in 2/4 plays on a clock in 4/4.** Two of its bars are one of the clock.
- **The clock has the tempo.** Changes of the tempo in the file do nothing.
- **It goes around,** a loop of four bars as well as a whole song. Bar 20 of the clock is
  bar 20 of the song. So one that you choose in the middle of a jam comes in at that place, and
  you hear it from its beginning after the next start of the clock.
- **On a [chord loop](https://liken.sh/midi/docs/guides/follow-a-chord-loop/),** a file that is no longer than the
  loop ends where the loop ends. The notes of the file stay as they are.
- **Your sounds and levels stay.** The player sends notes only. It holds them as the
  sustain pedal of the file does, but leaves out bends, volume, and the choice of sounds.

## Add more files

The player reads its files again when they change, and the music goes on meanwhile:

```sh
kubectl -n music create configmap songs --from-file=songs/ --dry-run=client -o yaml \
  | kubectl replace -f -
```

`songs/` is a directory with all of them. One name with a space or an umlaut stops the command, so
rename those files first. `replace` also takes out the songs that are gone from the directory. With
`kubectl apply`, a song from step 1 would stay in the `ConfigMap`.

The kubelet takes up to a minute to bring a changed `ConfigMap` to the pod. The new name is then in
`status.patterns` after a few seconds.

**The pod can say `1/2` and `CrashLoopBackOff` after a change. That's normal, and the music goes on.**
Its second container, `list`, ends each time to report the new list, and the kubelet waits before it
starts the container again. After several changes in ten minutes, that takes up to 5 minutes, and
newer files come into `status.patterns` only then. When something is wrong with `list`, `Ready` says
so.

A `ConfigMap` holds up to 1 MiB, which is dozens of songs, and has no folders. For a collection,
or to keep the names of your files, name a `PersistentVolumeClaim` in place of the `ConfigMap`:

```yaml
  files:
    persistentVolumeClaim:
      claimName: midi-files
```

- **A folder is a genre.** `blues/long-gravel-road.mid` is `blues · long gravel road` on the live view, and `shift`
  with `]` goes to the next genre.
- **For a git repository,** make the claim with
  [`git-csi-driver`](https://liken.sh/git/docs/guides/read-only/#a-claim-on-a-repository). A push then
  adds a song.
- **On a share of a NAS,** the machine doesn't notice a file that another computer adds. Delete the
  pod, and the next one finds it.
- **Everybody has to be able to read the files,** because the player runs as the user 65534.

The name of a pattern is the one of the file in lowercase letters, with hyphens. When `rock/` and
`blues/` both have an `intro.mid`, the names are `rock-intro` and `blues-intro`. So a second `intro`
changes the name of the first one, and you have to choose it again. A `Sequencer` has room for 128 files.

## When a file doesn't play

`kubectl -n music describe sequencer song` names each file that can't play, and says why. The others
play on.

| What it says | What to do |
|---|---|
| `NothingToPlay` | The player found no file that it can play. Check the name of the `ConfigMap`, and that the files end with `.mid` or `.midi`. |
| `MeterNotPlayed` | The song is in 3/4 and the clock in 4/4, or the other way around. Change the clock, or choose another file. |
| `3 of the 8 bars aren't in 4/4` | The song changes its meter too often for a clock, which has one. A few odd bars are fine: they get rests at their end, so that the next bar begins with everybody's. |
| `a MIDI cable can't carry more than 500 beside the clock` | The file has thousands of notes at a time. No synthesizer could play them, and the clock would stumble. |
| `ContainerRestarting`, with the container `list` | Read its log: `kubectl -n music logs song -c list`. The music goes on, but new files don't come into the list. |
| `the file is cut off in the middle` | Download or export it again. |
| `the file has format 2` | It has several songs in one file. Open it in a DAW, and export each one. |
| `the file counts its time in seconds` | It has no beats that a clock could follow. Open it in a DAW, and export it with ticks. |

When `Ready` is `True` and you hear nothing, read the log of the pod `song`. It says which file plays,
and why it's silent. A song without drums is silent on channel 10, and a file of drums on every other
channel.

## Put the files into an image

An image can have the files too. Then you need no `files` in the `Sequencer`:

```dockerfile
FROM ghcr.io/liken-sh/midi-operator-file-player:<version>
COPY songs/ /files/
RUN ["/file-player", "index"]
```

The last line writes the list, and fails the build when a file can't play. The image has two tunes
of its own in `/files/classical`, which play when a `Sequencer` has no `files`.
