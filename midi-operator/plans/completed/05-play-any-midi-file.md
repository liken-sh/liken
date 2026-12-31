# 05, Play any MIDI file

Proposed and built on 2026-12-30: the image `midi-operator-file-player`, `spec.files` of a
`Sequencer`, and the reader `midifile/`, which the drums share. Two drills are pending: a real
synthesizer that plays files from the internet and from a DAW, and a real kubelet that restarts
the container `list` for each new list.

[Plan 02](02-a-clock-and-sequencers.md) has the clock, the kind `Sequencer`, and the drums. This
adds a program that plays the files of somebody else. A person finds a `.mid` file, puts it into a
`ConfigMap`, chooses it on the live view as they choose a drum pattern, and starts the clock. It
has to sound right the first time, without a change to the file.

## Which part of a file plays

A `Sequencer` plays one channel of a synthesizer. Most files have several: a piano, a bass, and
drums on channel 10.

- On channel 10, the player plays the drums of the file. On any other channel, it plays everything
  else, with the one sound of that channel. The number of a channel in the file counts for nothing.
- A file with notes on only one channel is drums when that's channel 10, and otherwise isn't. Some DAWs
  export drums on channel 1. A word that begins with "drum" in the name or the folder says so. A
  "drummer" doesn't count.
- A `Sequencer` without anything to play in a file is silent, and its log says why. Before this rule, a
  piano piece played the drum kit of the second `Sequencer`.

So one `Sequencer` beside our own drums plays a whole song, and a second one on channel 10 adds the
drums of the file. The live view moves both together, because their patterns have the same names.

**Set aside: one `Sequencer` for several channels.** The router gives a program one cable that is
bound to one channel, and the live view has a row for each. A whole song on 16 channels would also
play its own drums over ours, and take channels that people play.

**Set aside: the part of the file with the channel of the `Sequencer`.** One on channel 2 would play
only the bass of a song, and one on channel 5 nothing or everything. A person would have to know
the channels of each file. To choose one instrument of a song, export it from a DAW as a file of its
own. If people want this often, a field can name the channel of the file.

## What the player sends

It sends notes, and nothing else of the file. A Program Change or a volume of a file would replace the
sound and the level that a person chose, and nothing would bring them back. A bend that the player
never ends would leave the channel out of tune. The sustain pedal matters for how a piano piece
sounds, so the player holds each note until the pedal goes up.

Notes end as those of the bass do: at a stop, when the clock is gone, when the program ends, and when
another file begins. All Notes Off follows in the rest after the last note of a bar, but not on
channel 10.

## The clock is the boss

- **Tempo:** the clock's. The list has the tempo that lasts longest in the file, for a person who
  wants to set it.
- **Bars:** each bar of the file begins with a bar of the clock. Empty bars before the first note are
  left out. A pickup plays at the end of bar 1. A shorter bar gets rests at its end, and a longer one
  takes several bars. When more than an eighth of the bars differ, the file is refused with the reason,
  because it would sound broken.
- **Meter:** the one that most bars have. A file in another meter than the clock is silent, and `Ready`
  is `MeterNotPlayed`, as with the drums.
- **2/4:** two bars become one of 4/4, for each file whose bars are half a bar of 4/4. Marches and
  ragtime are in 2/4, and clocks and drums are in 4/4. The list says 4/4, so such a file no longer
  plays on a clock in 2/4. A file in 6/8 has bars as long as those of 3/4, but its beats are elsewhere:
  a jig on a waltz sounds wrong, so it stays silent there. Two bars of 3/8 on a clock in 6/8 would be
  right and as cheap as 2/4. Nobody has asked for it.
- **Without a choice,** the first file in the clock's meter plays. The first file by name could be a
  waltz, and somebody who has just dropped in two files would hear nothing. The player keeps the first
  file of each meter loaded, because it learns the clock's meter only when bar 1 begins. A new file
  that comes before the one that plays goes behind it in the list. When no file fits, `Ready` is
  `MeterNotPlayed`. Files that are silent on the channel are at the end of the list, so none of them
  plays while another one could sound. So two `Sequencer`s with the same files, one on channel 10 and
  one on another, can begin with different files.
- **Place:** the bar of the clock, modulo the bars of the file. The player keeps no place of its own. So a
  pod that starts again joins in the right bar, and two `Sequencer`s with one file agree. The price is
  that a song chosen in the middle of a jam begins in the middle.
- **It goes around,** loops and songs alike. Nothing in a file says which of the two it is.
- **Count-in:** silent.
- **Chord loop:** a file that is no longer than the loop starts again with it. A longer one goes on by
  the clock's bars. The notes stay as they are, because a melody that moves to other chords is no
  longer that melody.

## Files in a `Sequencer`

`spec.files` is new and optional. It names one place:

```yaml
files:
  configMap: { name: songs }
  # or
  persistentVolumeClaim: { claimName: midi-files }
```

A `Sequencer` without it has the same pod as before, with the same version, so an upgrade restarts
nothing. `status.pattern` is new too: the file that plays while `spec.pattern` is empty. The live view
shows it, so that the first try has a name. We considered three ways without a new field. An image for each collection of songs needs a
build for each new song. A `ConfigMap` with a fixed name would be a rule that nobody can see in the
object. A whole pod template would let a `Sequencer` mount anything of the machine. A git repository
comes through a claim of `git-csi-driver`.

The list of patterns came from the file `/sequencer.yaml` of the image, once. The files of a person
change while the program runs. So the program writes `/list/sequencer.yaml`, and a container `list`
of the operator's image watches it. It ends with the list as its termination message, and the kubelet
starts it again. The program never restarts, and no container has a token for the API server. After
several changes in a few minutes, the kubelet waits up to 5 minutes before it starts the container
again, so the status can be late. The music isn't.

The kubelet keeps only the message of the container that ended last. So `list` leaves the list in its
message as soon as it starts, and the operator takes it with any exit code. Otherwise a restart of the
machine would lose it. The next pod can give its files other numbers, so the operator selects no
file until it has the list of this pod.

**The price is that `kubectl get pods` can say `CrashLoopBackOff` for a pod that is fine.** The manual
says so. One other way is clean: the driver mounts a directory of the machine at `/list` through the
claim's CDI spec, and the node's pod watches it and publishes the list in the `MidiPort`. No container
ends for that, the list can be longer than 4 KiB, and the images without files could use it too. It
changes the driver that every clock depends on, the API of `MidiPort`, and what a claim leaves behind on
the machine, so it needs a plan of its own.

Whoever may create a `Sequencer` may now also read each `ConfigMap` and claim of its namespace. They
could already run any image there.

## Names

The name of a pattern is the file's name, in lowercase with hyphens. The folder is the style, which the
live view shows as the genre. When files in several folders have one name, each gets its folder into
it: `rock-x` and `blues-x`. The names come from the files that are there and not from which came
first. So two `Sequencer`s with the same files, and the next pod, have the same names, and a name never
moves to another song. The price is that a new `blues/x.mid` renames `x`, and `Ready` says that `x` is
gone. Files of one folder get `x` and `x-2`. A file keeps its number while it
exists, and a new one takes a number that no file had, because the operator says the number again in
each bar. There are 128 numbers, so further files are refused.

inotify says when the files change, and also when somebody lets everybody read them. It covers the link that the kubelet replaces in a `ConfigMap`. It
doesn't cover a file that another computer writes to a share, because the kernel never learns of it. The
manual says to delete the pod.

## Files that can't play

Each one is in the message of `Ready`, with a reason in plain words, and the others play. When there's
nothing to play, `Ready` is `False` with the reason `NothingToPlay`. A bad file never ends the program.
When the file that plays is replaced by a broken one, the old notes go on.

The reader takes formats 0 and 1, any number of ticks, running status, SysEx, and junk after the last
track. It refuses format 2, which has several songs, a time in seconds (SMPTE), which has no beats, and a
file that is cut off. A note that never ends gets the end of its bar.

A file comes from the internet, so its size decides the time and the memory: at most 2 MiB for a file,
which takes half a second to read, and 1,000 files. The reading runs in its own goroutine and never
holds up a tick. Links that lead out of the directory are refused. A MIDI cable carries 3,125 bytes a
second. So a file with more than 250 notes a second in a bar, at its own tempo or at 120, is
refused, and half of the cable is left for the clock and the others. Two fuzz tests check the reader and
what becomes of the notes. They ran for a minute each, with 8.5 and 4.3 million files, and found
nothing.

The reader of the drums took a note with a byte over 127, which the drums would have failed on. A test
showed it, and the shared reader refuses it.
