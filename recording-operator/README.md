# recording-operator

`recording-operator` records a session of your studio, such as a
practice, to one file for each instrument. You create a `Recording`,
play, and set `spec.armed` to `false` at the end. Nobody has to watch a
computer in between.

The recorder saves the audio to a disk of the machine that has the audio
interface, and syncs it all the time. If the pod dies, the machine
restarts, or the mixer loses power, the recording goes on in the same
files. The missing time becomes silence on every track, and the status
counts it. After the session, a `Job` copies the files to your archive,
compares each copy with the original, and only then deletes the
original. An archive that is offline gets the files when it returns.

It depends on [`audio-operator`](../audio-operator/), which publishes the
audio interface as a device that a pod can
[claim](https://liken.sh/docs/concepts/claiming-hardware/), and on
[`studio-operator`](../studio-operator/), whose `Studio` has the names of
the channels.

A [`Recorder`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/)
can show the state of the studio on a monitor, with the last seconds of sound
of each input. A closed red frame means that audio is being saved. The space
bar starts and stops a session. The screen can also be a tuner, for a guitar or
to practice intonation.

With a song on a phone that is plugged into the mixer, the keyboard can take the
vocals, the guitar, or another part out of it while it plays, so that somebody in
the room can
[play that part](https://liken.sh/recording/docs/guides/play-along/). A session
then also saves the song and each of its parts, in time with its own tracks. A
fault of the song never costs one of those tracks.

The keyboard can also
[record a song in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/):
a guitar, then a voice over it, then a bass. A program plays the earlier layers and a
click back into the mixer. Every take stays, and no key deletes sound.

If the `Studio` names an instrument that plays over MIDI, a session also
saves its notes, as a MIDI file that lines up with the audio. That needs
[`midi-operator`](../midi-operator/). A fault of the notes never costs audio.

## The kinds

A `Recording` is one session, namespaced. It names a `Studio`, the
channels to record, and two volume claims. The condition `Capturing` says
whether audio is being saved now, `Continuous` whether any was lost, and
`Archived` whether the archive has every file. `NotesCaptured` is there only
for a `Studio` with instruments. With `spec.chords`, a `Job` finds the chords that somebody
played after the archive has the session, and writes them to `chords.yaml` beside the tracks.
`ChordsSaved` says how that went, and a fault of it never costs audio.

A `Recorder` has the settings that every session of a studio repeats, also
namespaced. It can run a screen and a keyboard on any `liken` machine. The
condition `ScreenReady` says whether its pod runs. With `spec.live`, the
screen also shows the levels and the notes between sessions. No sound is
captured for that. With `spec.tuner`, the screen shows the pitch of the
loudest player. A pod of its own then listens to the microphones all the time, also when nobody
records, and saves none of the sound ([`recorder/TUNER.md`](recorder/TUNER.md)). It has a claim for a `Sink` of the same machine, so the
`Studio` needs a `playback`. `TunerReady` says whether it can listen. With `spec.playAlong`, one more pod
listens to the channels of a phone all the time, splits the song into its parts,
and plays the ones that are left back to the mixer. While the mixer doesn't mute the
phone, people hear the phone itself, and the pod plays nothing. `PlayAlongReady`
says whether it can. With `spec.chords.inputs`, a pod finds the chords that somebody plays on
the inputs that it names, and those of a song, and `ChordsReady` says whether it can hear them. With `spec.layers`, a pod plays the layers of a `Song`, and `LayersReady`
says whether it can. With `spec.clock`, a pod sends a `MidiClock` of
[`midi-operator`](../midi-operator/) at the speed of the mixer, so that sequencers stay in
time with the recording. `ClockReady` says whether somebody can start it.

A `Song` is music that somebody recorded in layers, also namespaced. It has the
layers, the click, and every take. A take names a stretch of a `Recording`, so a
`Song` has no sound of its own, and deleting one deletes no file.

## A session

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
  timeZone: America/New_York
```

The manual is at [liken.sh/recording](https://liken.sh/recording/), and
[`plans/00-design.md`](plans/00-design.md) is the design.

MIT. See [LICENSE](LICENSE).
