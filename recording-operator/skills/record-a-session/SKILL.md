---
name: record-a-session
description: "Write a Recording for a Studio, check that it captures, mark moments, disarm it, find the WAV files and session.yaml in the archive, change markers afterward, and delete a session with or without its audio. Use when recording a practice, rehearsal, or concert to one track per instrument, when the notes of a keyboard or a synthesizer should be saved as MIDI beside the audio, when a session should also have the song that somebody plays along to and each of its parts, when choosing channels or groups to record, or when a session has to end."
---

This skill is the guide at https://liken.sh/recording/docs/guides/record-a-session/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Record a session

When you finish this guide, your archive has one WAV file for each
instrument of a session, and a `session.yaml` that describes it.

You need the operator [installed](https://liken.sh/recording/docs/guides/install/), with an outbox
and an archive, and a `Studio` in the same namespace whose `Ready`
condition is `True`:

```sh
kubectl -n music get studio practice-room
```

## 1. Arm

Create a `Recording`. It starts at once. To start one with a key instead,
see [Start and stop with a keyboard](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/).

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recording
metadata:
  name: tuesday-practice
  namespace: music
spec:
  studio: practice-room
  channels:
    include: [drums, vocal]
    exclude: [snare]
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
```

`channels` takes the names of channels and groups of the `Studio`. Leave
it out to record every channel that has a name. All channels of a
session must be on one audio interface.

`timeZone` sets the date and time in the name of the archive's
directory. Without it, the operator uses UTC.

To end the session by itself after some time, for example because you could
forget it, set `maxDuration`, such as `4h`. It counts from the first
sample, and you can change it during the session. Without it, the session
lasts until you end it.

You can't change the other fields later, so to correct one, end the session
and create another `Recording`. The operator copies the wiring of the
`Studio` when the session starts, so you can edit the `Studio` during a
session. The change applies to the next one.

## 2. Check that it captures

Wait until audio is being saved, before you play:

```sh
kubectl -n music wait recording/tuesday-practice --for=condition=Capturing --timeout=2m
kubectl -n music get recording tuesday-practice
```

```
NAME               STUDIO          PHASE       CAPTURING   REASON        GAPS   STARTED   ARCHIVED
tuesday-practice   practice-room   Recording   True        SavingAudio   0      12s       False
```

If `CAPTURING` isn't `True`, the `REASON` says why.
[Troubleshoot a session](https://liken.sh/recording/docs/guides/troubleshoot/) explains each one.
Leave a `kubectl get recording tuesday-practice --watch` open if you want
to see a problem while you play. A line appears when something changes.

`Capturing` says that audio is being saved, and not that you can hear
anything in it. A muted input of the mixer records silence. Before a
session that matters, record a minute and listen to it.

The files continue through these events, with silence for the time that
is missing:

- The recorder's pod is deleted, or its machine restarts.
- The mixer loses power, or its cable is pulled and put back.
- PipeWire restarts.

## 3. Mark a moment

A marker names a moment that you want to find again. Give it a time in
UTC:

```sh
kubectl -n music patch recording tuesday-practice --type=json -p '[
  {"op": "add", "path": "/spec/markers", "value": []},
  {"op": "add", "path": "/spec/markers/-", "value": {"time": "2026-12-22T00:42:10Z", "label": "second chorus"}}
]'
```

The first operation replaces the whole list, so leave it out when you
add the next marker.

## Save the notes too

If the `Studio` names an
[instrument that plays over MIDI](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi),
every session also saves what somebody plays on it. You don't set
anything in the `Recording`. You need
[`midi-operator`](https://liken.sh/midi/docs/guides/install/), because the
recorder claims the MIDI ports of the instrument:

- each keyboard in `playedFrom`;
- the output of the instrument itself, which has what somebody changes on
  its front panel.

Each port takes one virtual cable of its machine for as long as the
session lasts. A machine has 4 of them unless you
[add more](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables).
Two instruments that are played from the same keyboard share one cable for
it.
A keyboard that a [live screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays)
shows takes one more.

Check it with `NotesCaptured`, a condition that only a `Recording` with an
instrument has:

```sh
kubectl -n music get recording tuesday-practice -o jsonpath='{.status.conditions[?(@.type=="NotesCaptured")].message}{"\n"}'
```

```
The recorder saves the notes of keys of synth, out of synth
```

**The audio never waits for the notes.** The recorder claims only the
ports that are there when it starts. If a keyboard is unplugged then, or no
virtual cable is free, the session records without that port, and
`NotesCaptured` is `False` and says why. A keyboard that you plug in later
is part of the next session. One that you unplug during the session and
plug in again goes on.
[The notes aren't saved](https://liken.sh/recording/docs/guides/troubleshoot/#the-notes-arent-saved)
explains each reason.

## Save the song that you play along to

If a `Recorder` in the namespace
[splits a song into its parts](https://liken.sh/recording/docs/guides/play-along/), a session can save
that song too, with each part in files of its own. The space bar sets this up
for every session that it starts. In a `Recording` that you write yourself, name
the `Recorder`:

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recording
metadata:
  name: tuesday-practice
  namespace: music
spec:
  studio: practice-room
  channels:
    include: [drums, vocal]
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  playAlong:
    recorder: practice
```

Check it with `PlayAlongCaptured`, a condition that only a `Recording` with
`playAlong` has:

```sh
kubectl -n music get recording tuesday-practice -o jsonpath='{.status.conditions[?(@.type=="PlayAlongCaptured")].message}{"\n"}'
```

```
The recorder in the pod tuesday-practice-play-along saves the song in 14 tracks
```

**Your tracks never wait for the song.** A second pod saves it, which starts
after the first sample of the session. If the splitter isn't ready when the
session starts, that session has no song. Whatever happens to the song,
`Capturing`, `Continuous`, and `Archived` are only about your tracks.
[The song isn't saved](https://liken.sh/recording/docs/guides/troubleshoot/#the-song-isnt-saved)
explains each reason.

The song takes space in the outbox, and more than most sessions: with 6 parts it
has 14 tracks, which take 7.3 GB an hour at 48 kHz. When the outbox has room for
less than an hour of your own tracks, the song stops, and your tracks go on.
**So a very long session ends earlier with a song than without one**, because the
song has used some of the space by then. With 100 GB free, a session of 18 tracks
lasts about 6.5 hours with the song and 10.7 hours without it.

The outbox claim must let two pods of one machine use it, as `ReadWriteOnce` and
`ReadWriteMany` do. With `ReadWriteOncePod`, sessions have no song.

## Record one part over the other

A session is one performance. To play over what you recorded before,
[record a song in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/).

## 4. Disarm

```sh
kubectl -n music patch recording tuesday-practice --type=merge -p '{"spec":{"armed":false}}'
kubectl -n music wait recording/tuesday-practice --for=condition=Archived --timeout=30m
```

The recorder finishes its files, and then a `Job` copies them to the
archive. It reads each copy back and compares it with the original
before it deletes the original from the outbox. A session that has ended
can't be armed again.

If the archive doesn't answer, the audio stays in the outbox, and the
operator tries again, at first after a minute and later every hour. You
don't have to do anything when the archive is back.

## 5. Find the files

The `Recording` says where they are:

```sh
kubectl -n music get recording tuesday-practice -o jsonpath='{.status.archive.directory}{"\n"}'
```

The directory has the name of the `Studio` and the time of the first
sample:

```
practice-room/2026-12-21-1915/
  kick.wav
  overhead-left.wav
  overhead-right.wav
  vocal.wav
  synth.mid
  session.yaml
```

Every track is a mono WAV file with 24 bits, and all of them have the
same length, so they line up when you import them into an audio editor.
If you played to [a MIDI clock](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#record-a-jam),
`session.yaml` has its `tempo`, and where in the files the bars are.

`session.yaml` has the wiring and the groups, each marker with its
position in the audio, and each gap with its position and length. It also
has the length in bytes and the SHA-256 hash of each track. To check
later that a file is still the one that was recorded, compare its hash:

```sh
sha256sum kick.wav
```

`synth.mid` has the notes of the instrument `synth`, with a track for each
port and MIDI channel. The track has the name of the sound that the channel
played at the start, if a `Synthesizer` told it. The file begins with the
audio and has a constant tempo of 120 beats per minute, so import it at the
start of the tracks. A note then lines up with its sound.

A session with [a song](#save-the-song-that-you-play-along-to) has one more
directory:

```
practice-room/2026-12-21-1915/
  play-along/
    song-left.wav
    song-right.wav
    vocals-left.wav
    vocals-right.wav
    guitar-left.wav
    guitar-right.wav
    ...
    session.yaml
```

`song-left.wav` and `song-right.wav` have the whole song, and the other files
have its parts, also the ones that nobody heard. They begin at the same sample as
the session's tracks, so import the files of both directories at the start, and
everything lines up. The first seconds are silent, because the second pod starts
after the session. That is why its `session.yaml` always has a gap at the start.
If a song plays already when the session starts, what you hear of it in those
seconds isn't saved. **To save a song from its first note, start the session, and
then the song.** You hear it some seconds after the phone sends it, and by then the
second pod usually runs.

`without` in that `session.yaml` says which parts were out, and from when.
`alignedTo.exact` is `true` when every sample is known to be at its place. It is
`false` after a restart of the splitter or of PipeWire, for example. Some of the
song can then be a few milliseconds away from its place.

The operator archives the song after the tracks, so `Archived` can be `True`
before the directory is complete. Wait for the song with its own condition:

```sh
kubectl -n music wait recording/tuesday-practice --for=jsonpath='{.status.conditions[?(@.type=="PlayAlongCaptured")].reason}'=FilesVerified --timeout=30m
```

A session with a MIDI clock can have a directory `pods` too, with
[the notes of the sequencers](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#the-notes-of-the-sequencers).

`startedAt` and `endedAt` are the times at which the first and the last
sample were played, by the clock of the machine. No sound card runs at
exactly its nominal sample rate, so the time between the two can differ from
`length` by about a second after a few hours. The positions of the markers
take that into account. If the clock of the machine was changed during the
session, a marker can be away from its moment by as much as the clock moved.
A `session.yaml` from an earlier release has no `endedAt`, and its markers
keep their positions when you add others.

**Check the length.** Compare it with how long you played:

```sh
kubectl -n music get recording tuesday-practice -o jsonpath='{.status.length}{"\n"}{.status.conditions[?(@.type=="Continuous")].message}{"\n"}'
```

`Continuous` is about the time between the first sample and the last one.
If the mixer lost power before the end and never came back, the recording
just stops there, and that isn't a gap. The message has the time of the
last sample, and it says how much earlier that was if you disarmed a
minute or more after it.

**Copy the tracks before you edit them.** If the length or the header of
a track in the archive changes, for example because you trimmed it in
place, the operator can't change the session's markers any more. The
`Job` that writes them checks both, and it fails with `NameConflict`. It
doesn't read the audio again, so it accepts an edit that keeps the length
and the header. Only the hash shows such an edit.

If another `Recording` of the namespace already has the directory, the
operator adds the name of this one to the end.

## The chords of a session

The operator can also write down the chords that somebody played. List the inputs in `spec.chords`
when you create the `Recording`, by the names of the `Studio`: a channel, a group, an instrument, or a backing
track.

```yaml
spec:
  chords:
    inputs: [guitar, synth]
```

A session that a key on the screen starts has the `chords.inputs` that its `Recorder` had at that
moment. You need no screen and no `Recorder` for this, and you can't add the field later.

**The audio comes first.** One more `Job` starts after the archive has every track, reads them
there, and writes `chords.yaml` beside `session.yaml`. It needs one core for about 2 minutes for each hour
that somebody played on an input. A smaller machine needs more. Wait for it with its own condition:

```sh
kubectl -n music wait recording/tuesday-practice --for=condition=ChordsSaved --timeout=2h
```

The file has one line for each chord:

```yaml
inputs:
- name: guitar
  tracks:
  - guitar
  chords:
  - {offset: 0:01:02.500, offsetFrames: 3000000, length: 0:00:02.000, lengthFrames: 96000, chord: Am}
  - {offset: 0:01:04.500, offsetFrames: 3096000, length: 0:00:02.000, lengthFrames: 96000, chord: C/G}
```

- `offset` is the place in the tracks as hours, minutes, and seconds, and `offsetFrames` is the
  same in samples. All tracks have it at the same place.
- Between two chords there can be a gap. Nobody played there, or the program wasn't sure of the name. It
  leaves such a name out.
- `C/G` is a C with a G in the bass. `A5` is a chord on A whose third the program couldn't
  hear, so it can be major or minor.
- `chords: []` means that no chord was found, such as on a track with a voice alone.

`session.yaml` lists the file with its size and its hash under `chords`.

**The names are a start, and you can correct them.** The program can be wrong, above all about jazz chords, a loud
band around an open microphone, and a guitar with much distortion. The operator never replaces the file, also when you change the
markers later. It then writes the hash of your version to `session.yaml`.

When a `Job` fails, the audio is in the archive all the same, and
[The chords aren't saved](https://liken.sh/recording/docs/guides/troubleshoot/#the-chords-arent-saved) has the reasons.

## Change the markers afterward

You can edit `spec.markers` at any time. After the session, the operator
starts another `Job` that writes `session.yaml` again and leaves the
audio alone. `Archived` is `False` with the reason `MarkersChanged` until
it is done. That works only while the tracks in the archive are the ones
that it wrote.

## Delete a session

The `Recording` stays after the session as its record. You can delete it
when you don't need it, and the files in the archive stay.

If you delete a `Recording` that isn't archived yet, the operator ends
the session, archives it, and only then lets the object go. So
`kubectl delete` can take a while. To see what it waits for, read the
`Archived` condition. It also waits for the song and for the notes of the
sequencers, and `PlayAlongCaptured` and `PodsCaptured` are about those. It waits for the
[chords](#the-chords-of-a-session) while their `Job` works, but not when it failed.

To delete a session with its audio, set an annotation before you delete
the object:

```sh
kubectl -n music annotate recording tuesday-practice recording.liken.sh/discard-audio=true
kubectl -n music delete recording tuesday-practice
```

**That deletes the audio in the outbox, also the song's, and you can't get it
back.** It
doesn't touch the archive. If a part of the session was archived before
that, those files stay there. The annotation has no effect until you
delete the `Recording`.
