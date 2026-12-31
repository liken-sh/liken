---
name: troubleshoot
description: "Find out from a Recording's conditions why a session waits, stopped capturing, has gaps, or isn't archived, and fix it, with every reason of Capturing, Continuous, Archived, NotesCaptured, and PlayAlongCaptured, and of ScreenReady, LiveReady, PadsReady, TunerReady, ChordsReady, PlayAlongReady, and LayersReady of a Recorder. Use when Capturing is False or Unknown, when a Recording stays Pending, when GAPS isn't 0, when an archive Job fails with NameConflict, CopyFailed, Missing, EarlierAudioMissing, or OutboxMissing, when a pod or a Job is refused or can't start, when the outbox is nearly full or its disk is too slow, when a session ended by itself with TimeLimitReached, when the MIDI file of a session is missing or NotesCaptured is False, when a session has no play-along directory or PlayAlongCaptured is False, when a live screen shows no levels or no notes, when the pads of a MIDI keyboard do nothing, when the tuner of a screen shows no pitch or says that it can't hear the mixer, when nobody hears the song that somebody plays along to, it comes some seconds late, or a letter doesn't take its part out, when no chords of that song are found, when nobody hears the layers of a song or LayersReady is False, when the screen of a Recorder is dark, shows Unknown or Not ready, says that a session isn't saved or has no audio, or the space bar does nothing, or when a deleted Recording doesn't go away."
---

This skill is the guide at https://liken.sh/recording/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot a session

A `Recording` has three conditions, and each has a reason and a message
with the names and values involved. Read those first:

```sh
kubectl -n music describe recording tuesday-practice
```

- **`Capturing`** is about this moment. Is audio being saved?
- **`Continuous`** is about the whole session. Was any audio lost?
- **`Archived`** is about the files. Does the archive have all of them?

A `Recording` whose `Studio` has instruments has a fourth one,
[`NotesCaptured`](#the-notes-arent-saved). One with `spec.playAlong` has
[`PlayAlongCaptured`](#the-song-isnt-saved). Neither says anything about the
session's tracks.

A session that goes well has `Capturing=True` with the reason
`SavingAudio`. For any other reason, look in the sections below. The recorder's own log is in its
pod, and the archive's is in the pod of its `Job`:

```sh
kubectl -n music logs tuesday-practice-recorder
kubectl -n music logs job/tuesday-practice-archive
```

The scheduler refuses a pod for a moment while another pod gets, or gives
back, a device that both need. So a pod of the `Recorder`, or the second pod
of a session, is still starting for the first five seconds, and only then has
the reason `Unschedulable`.

## The session waits to start

`Capturing` is `False`, and the operator has created nothing yet. The
session starts by itself when you fix the cause.

| Reason | What to do |
| --- | --- |
| `StudioKindMissing` | Install [`studio-operator`](https://liken.sh/studio/docs/guides/install/). |
| `StudioNotFound` | Create the `Studio`. If the name in `spec.studio` is wrong, delete the `Recording` and create another. |
| `StudioNotReady` | The message repeats what the `Studio` says. [Describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains it. |
| `ChannelNotFound`, `NoChannels` | `spec.channels` has a name that the `Studio` doesn't have, or it leaves out everything. Create another `Recording`, or add the name to the `Studio`. |
| `SeveralSources` | The channels are on more than one audio interface. Create one `Recording` for each interface. |
| `SourceNotFound` | The interface is gone since the `Studio` was checked. Plug it in. |
| `SourceMuted`, `SourceVolumeNotUnity` | See [The `Source` is muted or scaled](#the-source-is-muted-or-scaled). |
| `SourceHeldByRecording` | An older `Recording`, which can be in another namespace, has the interface. The message names it. See [Another session has the interface](#another-session-has-the-interface). |
| `TimeZoneUnknown` | `spec.timeZone` isn't an IANA name, such as `Europe/Paris`. Create another `Recording`. |
| `CreateRefused` | The API server refused the pod, the claim, or the `ConfigMap` of the session, and the message has its answer. A `ResourceQuota` or an admission policy of the namespace is the usual cause. The operator tries again after 30 seconds, and after several refusals every 5 minutes. |
| `NameTaken` | An object that isn't this session's has a name that the session needs. The message names it. Delete or rename it, or give the `Recording` another name. |

If the reason is `RepeatedName`, `RepeatedNumber`, `RepeatedSource`,
`UnknownMember`, or `GroupCycle`, the names in the `Studio` don't resolve. Correct the
`Studio`.

### Another session has the interface

One interface records one session at a time. The first `Recording` keeps
it until its session ends, even while the interface is unplugged. To give
it to the next one, end the first:

```sh
kubectl -n music patch recording <name> --type=merge -p '{"spec":{"armed":false}}'
```

The next session starts when the recorder of the first has stopped.

### The `Source` is muted or scaled

`audio-operator` can mute a `Source` or change its volume, and both
change what is recorded. Nothing in the audio shows it afterward, so the
operator waits until the `Source` is unmuted and at 100%. Set both on the
`Source` that the message names:

```sh
kubectl patch source <name> --type=merge -p '{"spec":{"mute":false,"volume":100}}'
```

If this happens during a session, `Capturing` becomes `False`, although
the recorder continues to save what it gets.

## The recorder doesn't run

`Capturing` is `False`, and a pod exists.

| Reason | What to do |
| --- | --- |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. Most often, another pod uses the interface, the interface is unplugged, or a volume claim doesn't exist. With `Insufficient cpu`, the other pods on the machine of the interface request so much that there isn't one CPU left for the recorder. Move one of them or lower its request, and the session starts by itself. |
| `RecorderStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting`. |
| `ContainerWaiting` | The kubelet can't start the container. The message has its reason, such as an image that it can't pull. For a volume or a device that isn't ready, the kubelet gives the reason only in an `Event` of the pod, so run `kubectl -n music describe pod tuesday-practice-recorder`. |
| `RecorderRestarting` | The recorder ended, and the message has its last line. The kubelet starts it again. |
| `RecorderEnded` | The kubelet ended the pod, for example because the machine ran out of memory or shut down. The operator creates another one. |
| `RecorderStopping` | The pod is being deleted. The next one starts when it is gone. |
| `DeviceMismatch` | The scheduler gave the pod another device than the session's interface, so the operator deleted the pod. It tries again after a minute. Please report this. |

An operator can't see who has an interface if it isn't a `Recording`. To
find a pod that has it, list the claims that are in use:

```sh
kubectl get resourceclaims -A
```

### The interface came back under another name

A `Source` is named after its machine and its USB port. If you plug the
interface into another machine, it becomes another `Source`, and the
session can't follow it. The message then says that the `Source` isn't
ready. Plug the interface back in where it was, or disarm the `Recording`
and create another one. The first part is archived as its own session.

### An older `audio-operator` refuses the class

The recorder's pod stays in `ContainerCreating`, and after two minutes the
reason is `ContainerWaiting`. An event in
`kubectl -n music describe pod tuesday-practice-recorder` names the
parameter `realtime`. Your `DeviceClass`
[allows realtime priority](https://liken.sh/audio/docs/guides/install/#allow-realtime-priority),
and this version of `audio-operator` is too old to know that.

Upgrade `audio-operator`, and the pod starts. If you want to stay on the
old version, remove `realtime` from the class. The session's
`ResourceClaim` still has the parameter, so delete the claim, and then the
pod:

```sh
kubectl -n music delete resourceclaim tuesday-practice-source --wait=false
kubectl -n music delete pod tuesday-practice-recorder
```

The operator creates both again, and the session goes on with the same
files. The audio that is already in the outbox stays, and the time without
a recorder is a gap. The names of the two objects start with the name of
the `Recording`. If that name is long, they have a shorter form of it,
which `kubectl -n music get pods,resourceclaims` shows. A session that you
create after the change of the class needs none of this.

## The audio stopped

The recorder runs, and `Capturing` is `False` with a reason of its own.
Each one ends by itself when its cause ends, and the lost time is a gap.

| Reason | What to do |
| --- | --- |
| `Connecting` | The recorder waits for PipeWire to connect every channel. If it stays, check that the pod of `audio-operator` on that machine is running, and that its version lets a client that isn't root connect. |
| `ChannelMissing` | The `Studio` names a channel number that the interface doesn't have. Correct the `Studio`, disarm, and create another `Recording`. |
| `SignalLost` | No audio has arrived for a second. Is the mixer on, and is its cable plugged in? If the machine's `audio-operator` pod started while the mixer was off, restart that pod. |
| `OutboxFull` | The outbox has no space left. The recorder keeps what it has saved and goes on when there is space. Delete old files there, or archive the sessions that wait. |
| `OutboxStalled` | The disk hasn't finished a write for a few seconds, or it's so slow that the recorder's memory is full and audio is being lost. In the first case the recorder keeps the audio in memory for now, and it loses audio if the disk doesn't continue soon. Check the disk, and whether the outbox is on a network share. |
| `OutboxFailed` | The disk refused a read or a write, and the message has its error. Check the permissions for user 1000 and the health of the disk. `Capturing` becomes `True` again only when the disk has confirmed new audio. |
| `OutboxLocked` | Another process has the files of the session. An old pod on a machine that doesn't answer can be the cause. |
| `Stopped` | The recorder is ending. Another one starts unless the session has ended. |

### The disk of the outbox is too slow

While `Capturing` is `True`, its message can say that the disk is falling
behind. No audio is lost yet, because the recorder keeps it in memory,
which holds about 10 seconds of 32 tracks at 48 kHz. The `Event` with the
reason `OutboxSlow` has the time that was left when the warning started.
The message goes away when the disk has kept up for 30 seconds.

If this happens more than once, look for what else uses the disk, such as
a backup, and move the outbox to a faster one.

### The outbox is nearly full

While `Capturing` is `True`, its message can say that the outbox has room
for less than an hour of audio. The `Event` with the reason `OutboxLow`
has the free space at the moment that this started. Archive other
sessions by disarming them, or delete files that don't belong to a
session. If you do neither, the recording stops with `OutboxFull` when
the space is used up.

If the recorder's pod is evicted while the outbox fills, and the archive's
`Job` can't be scheduled because of the taint
`node.kubernetes.io/disk-pressure`, then the outbox shares a filesystem
with the kubelet. Free space on that machine, and
[give the outbox its own filesystem](https://liken.sh/recording/docs/guides/install/#give-the-outbox-its-own-filesystem).

## The operator can't reach the recorder

`Capturing` is `Unknown` with the reason `RecorderUnreachable`. The
recorder may still be recording, so don't end the session because of
this. If it happens in every session, a `NetworkPolicy` probably blocks
the connection. [Let the operator reach the
recorders](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders)
has the rule. If it happens in one session, look at the machine that runs
the pod.

An operator that has just started keeps the last `Capturing` until the
recorder answers. If that takes longer than 10 seconds, it reports
`RecorderUnreachable`.

## The session has gaps

`Continuous` is `True` with the reason `NoGaps` until the first gap, and
`Unknown` with `NoAudioYet` before there is any audio. With the reason
`GapsRecorded`, the message has the number of gaps and their total
length. A gap is time that is missing. The tracks have silence of the
same length there, so everything after it is still in the right place.

After the session, `session.yaml` lists each gap with its position, its
length, its cause, and whether the length is exact or an estimate. Many
gaps of a few milliseconds mean that the machine or the interface didn't
keep up. The recorder requests one CPU, which gives it a large share of a
busy machine, but not a guarantee that it always runs in time. Claim the
interface through a `DeviceClass` that
[allows realtime priority](https://liken.sh/audio/docs/guides/install/#allow-realtime-priority),
give the machine less other work during a session, or use another USB
port.

`Continuous` never becomes `True` again after a gap.

A gap with the cause `recorderStopped` is at most 24 hours long. If the
machine's clock jumped by more than that while the recorder was stopped,
the audio after the gap is earlier in the files than its time says.

A machine that loses its power also loses the audio that the recorder
hadn't saved yet, which is about the last two seconds. When some of that
is silence in the files, it's a gap with this cause too, directly before
the longer one. The files keep what they have of those two seconds.

Audio that is missing at the end of a session is not a gap, because no
later audio needs its place. So `Continuous` can be `True` for a session
that lost its last half hour. After the session, the message has the time
of the last sample, and how long before the end of the session that was
if it was a minute or more. Compare `status.length` with how long you
played.

### The earlier audio is missing

`Continuous` is `False` with the reason `EarlierAudioMissing` when the
recorder no longer finds audio that it had saved. The message says how
much. The usual cause is a machine that started again without the
outbox's disk, for example after a power loss. The directory where the
disk was mounted still exists, so the recorder writes there, on another
disk.

The recorder goes on with what you play now, so you don't have to stop.
The earlier part is probably still on the outbox's disk. Don't delete the
outbox claim, and don't format the disk. After the session, continue with
[The archive has only a part of the session](#the-archive-has-only-a-part-of-the-session).

To prevent this, point the outbox's volume at
[a directory that exists only on its disk](https://liken.sh/recording/docs/guides/install/#give-the-outbox-its-own-filesystem).

## The files aren't archived

`Archived` is `False`. While a session lasts, its reason is
`SessionActive`, and after it, `RecorderStopping` and then `Copying`.
Those need nothing from you.

If `RecorderStopping` stays, the recorder's pod is on a machine that
doesn't answer. The archive waits until the pod is gone, because it could
still be writing. Start the machine again. If it is gone for good, the
audio in an outbox on its disk is gone too.

These failures repeat by themselves, first after a minute and later
every hour. The message has the time of the next try.

| Reason | What to do |
| --- | --- |
| `CopyFailed` | The archive refused a file or doesn't answer. Check its free space, and that it accepts writes from user 1000. |
| `VerifyFailed` | The archive returned other bytes than the `Job` wrote. Check the file server and its disks. The original stays in the outbox. |
| `OutboxFailed`, `OutboxLocked` | The `Job` can't use the files in the outbox, as in [The audio stopped](#the-audio-stopped). |
| `JobFailed` | The `Job` ended without a readable report. The message has what Kubernetes says about it, such as that it ran out of memory. |
| `Unschedulable` | The scheduler can't place the `Job`'s pod, and the message is the scheduler's. Check that the archive claim exists, and that the machine of the outbox runs. |
| `ContainerWaiting` | The kubelet can't start the `Job`'s container. The message has the reason, or the `Event`s of the pod do. An archive share that can't be mounted is a common cause. |
| `CreateRefused` | The API server refused the `Job` or its `ConfigMap`, and the message has its answer, such as a `ResourceQuota` that is used up. The operator tries again after 30 seconds, and after several refusals every 5 minutes. To try at once, set the annotation below. |

These need you first:

| Reason | What to do |
| --- | --- |
| `NameConflict` | The archive already has other files under this name, for example from a session whose `Recording` you deleted. Move or rename them. This also happens if you change the length or the header of a track in the archive, such as by trimming it, and change the markers afterward. Move the edited track away and put the original back. If you have no copy of the original, the markers in `session.yaml` have to stay as they are, and you can delete the `Recording` with the [discard annotation](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session). |
| `EarlierAudioMissing` | The archive has all that the `Job` found, and not the first part of the session. See [The archive has only a part of the session](#the-archive-has-only-a-part-of-the-session). |
| `OutboxMissing` | The outbox claim doesn't exist. See [The outbox claim is gone](#the-outbox-claim-is-gone). |
| `Missing` | One or more files of the session are in neither place, or the outbox has no directory of the session at all, or the `Job` can't confirm that they are in the archive. Did somebody replace the outbox claim or delete files? Compare the archive's directory with `status.snapshot.tracks`. |
| `UnknownFile` | The session's directory in the outbox has a file that the recorder didn't write. Move it away. |
| `SessionRefused` | The recorder's image doesn't understand the operator's session file. Use [the same version](https://liken.sh/recording/docs/guides/install/#go-back-to-an-older-version) of the operator and the recorder. If it refused only the tempo of a clock, you don't have to do anything: the next `Job` leaves the tempo out of `session.yaml`, and `status.tempo` has it. |

Then ask for another `Job`:

```sh
kubectl -n music annotate recording tuesday-practice recording.liken.sh/retry-archive=
```

The operator removes the annotation when it starts the `Job`. You can use
it with the other failures too, if you don't want to wait.

`FilesVerified` means that the archive has everything. `MarkersChanged`
means that it has all the audio, and that a `Job` is still writing your
new markers. `NothingRecorded` means that the session ended before any
audio arrived, so there is nothing to archive. The screen then says that the
last session has no audio. `Capturing` is `False`
with the reason `Disarmed` for every session that a person ended, and with
`TimeLimitReached` for one that [ended by itself](#the-session-ended-by-itself).

### The archive has only a part of the session

With the reason `EarlierAudioMissing`, the directory in the archive has
the later part of the session, and its files are complete and verified.
To add the first part:

1. Move the later part to another directory of the archive, because the
   first part goes to the same place.
2. Mount the outbox's disk on its machine again. Check that it has a
   directory named after the `Recording`'s uid:

   ```sh
   kubectl -n music get recording tuesday-practice -o jsonpath='{.metadata.uid}{"\n"}'
   ```

3. Set the annotation `recording.liken.sh/retry-archive`, as above.

You then have two directories, each with its own `session.yaml` and the
time of its first sample.

If the first part is lost, or you don't need it, accept what the archive
has. Set the annotation `recording.liken.sh/discard-audio` and
[delete the `Recording`](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session).
That deletes what is left of the session in the outbox, which includes
the first part if its disk is mounted. It doesn't touch the archive.

## The notes aren't saved

`NotesCaptured` is about the MIDI files of a session. **When it is `False`,
the audio is still recorded.** You can go on, or end the session, fix the
cause, and start another one. A recorder that runs is never restarted for a
MIDI port, because that would cost audio.

| Reason | What to do |
| --- | --- |
| `SavingNotes` | Nothing. The notes of every instrument are being saved, or they are in the archive. |
| `NotesPending` | Wait. No recorder has said yet whether it saves notes, or the operator can't reach it. |
| `NoPorts` | No MIDI port was there when the recorder started, so the session has no notes. Look at the `InstrumentsReady` condition of the `Studio`. Usually the keyboard is off or unplugged, or [`midi-operator`](https://liken.sh/midi/docs/guides/install/) isn't installed. |
| `PortsMissing` | The recorder has some of the ports, and the message names the others. Plug the keyboard in before you start the next session. |
| `PortsNotReady` | A pod with the MIDI ports couldn't start in 10 seconds, so the operator replaced it with one without them. The session has no notes. The message has the cause that is known. Often no virtual cable was free: each port of a session takes one, and so does each keyboard of a [live screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays). [Add a card](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables), or delete a pod that has one. |
| `Starting` | Wait. The recorder is opening the ports. |
| `PortMissing` | The device of a port left during the session. The recorder opens it again when it is back, and the other ports go on. |
| `PortFailed` | A device refused to open, or failed a read, and the message has the error. The recorder tries again by itself. |
| `OutboxFull`, `OutboxFailed` | The outbox didn't take the notes, as in [The audio stopped](#the-audio-stopped). |
| `Failed` | A fault of the recorder ended the part that saves notes. Please report this with the log of the pod. |
| `NotesLost` | The notes are saved, but some messages are missing, because a cable was pulled or its buffer was full. A note that was held then ends there. |
| `Missing` and other reasons of an archive | After the session, the archive has no MIDI file of an instrument, or somebody changed it. The message says which. The tracks are complete. |

## The song isn't saved

`PlayAlongCaptured` is about the song that somebody plays along to, which a
second pod saves with its parts. **When it is `False`, the session's own tracks
are still recorded and archived.** You can go on, or end the session, fix the
cause, and start another one.

| Reason | What to do |
| --- | --- |
| `SavingSong` | Nothing. The song and its parts are being saved. |
| `FilesVerified` | Nothing. They are in the archive, and the message has the directory. |
| `SongPending` | Wait. The session has no audio yet, or the second pod is starting, or the song waits for the archive of the tracks. |
| `SplitterNotReady` | The message says which of two things happened. The splitter wasn't ready when the session started, or there is no such `Recorder`: this session has no song. Or the splitter's `ResourceClaim` is gone, because somebody turned `playAlong` off or sent the song back on other channels: the song goes on when the splitter has the same claim again, and otherwise with the next session. The claim stays while another program of the `Recorder` uses it, such as the tuner, and then this reason doesn't come. Look at the condition `PlayAlongReady` of the `Recorder`, as in [The parts of a song don't work](#the-parts-of-a-song-dont-work). |
| `SignalLost`, `Connecting`, `ChannelMissing` | The splitter sends no audio. Usually it is restarting, and the song goes on by itself, with silence for the time that is missing. If not, look at `PlayAlongReady` of the `Recorder`. |
| `OutboxReserved` | The outbox has room for less than an hour of the session's own tracks, so the song stopped to leave it to them. It goes on when there is more. See [The outbox is nearly full](#the-outbox-is-nearly-full). |
| `OutboxNotShared` | The outbox claim has the access mode `ReadWriteOncePod`, so a second pod can't use it. Create a claim with `ReadWriteOnce` for the next session. |
| `OutboxFull`, `OutboxFailed`, `OutboxStalled`, `OutboxLocked` | The outbox didn't take the song, as in [The audio stopped](#the-audio-stopped). |
| `RecorderUnreachable` | The song may still be recorded. See [The operator can't reach the recorder](#the-operator-cant-reach-the-recorder). |
| `NothingRecorded` | The session ended before there was any audio of the song. |
| `StatusLost` | An older version of the operator had this session. What was saved is still in the outbox. See [Go back to an older version](https://liken.sh/recording/docs/guides/install/#go-back-to-an-older-version). |
| `Unschedulable`, `ContainerWaiting`, `RecorderRestarting`, `RecorderEnded`, `RecorderStopping`, `CreateRefused`, `NameTaken` | As in [The recorder doesn't run](#the-recorder-doesnt-run) and [The session waits to start](#the-session-waits-to-start), for the pod `tuesday-practice-play-along`. |
| `Copying`, `Discarding`, and the reasons of an archive | As in [The files aren't archived](#the-files-arent-archived), for the `Job` `tuesday-practice-play-along-archive`. The annotation for another try works for the song too. |

## The notes of a sequencer aren't saved

`PodsCaptured` is about the MIDI files of the
[sequencers](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#the-notes-of-the-sequencers). The tracks of
the session have their sound in any case. If a session with a clock has no such condition,
no `Sequencer` with a port followed the clock, the conductor wasn't ready, or the operator may
not read the kind `Sequencer`.

| Reason | What to do |
| --- | --- |
| `SavingSequencers`, `FilesVerified` | Nothing. The notes are being saved, or they are in the archive. |
| `SequencersPending` | Wait. The second pod is starting, the live view gives its virtual cables back for it, or the notes wait for the archive of the tracks. |
| `PortsNotReady` | The second pod waits for the ports. Often no virtual cable is free, and each `Sequencer` needs one more while a session saves its notes. With `live.notes`, that is the cable that the live view had. [Add a card](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables). The pod starts as soon as it gets them. |
| `ConductorNotReady` | The conductor's `ResourceClaim` for the `Sink` is gone, because somebody took `clock` out of the `Recorder` or changed the playback. The notes go on when the claim is there again. The claim stays while another program of the `Recorder` uses it, such as the tuner, and then this reason doesn't come. |
| `PortMissing`, `PortFailed`, `NotesLost` | A `Sequencer` went away, or its messages came faster than the recorder read them. The message names it. The other sequencers go on. |
| `Connecting`, `SignalLost` | The recorder needs the playback of the mixer for its clock. Check that the mixer is on. |
| `OutboxNotShared` | The outbox claim has the access mode `ReadWriteOncePod`, so a second pod can't use it. Create a claim with `ReadWriteOnce` for the next session. |
| `NothingRecorded` | The session ended before the second pod saved anything. |
| `StatusLost` | An older version of the operator had this session. The notes are still in the outbox. See [Go back to an older version](https://liken.sh/recording/docs/guides/install/#go-back-to-an-older-version). |
| `Unschedulable` | The scheduler can't place the second pod, and the message is the scheduler's. It has a lower priority than a session, so on a full machine it waits. |
| `CreateRefused` | As for [the session](#the-recorder-doesnt-run). If the message says that there is no `PriorityClass` named `recorder-conductor`, apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |

It shares all other reasons with [the session](#the-recorder-doesnt-run) and
[its archive](#the-files-arent-archived).

## The chords aren't saved

`ChordsSaved` is about [`chords.yaml`](https://liken.sh/recording/docs/guides/record-a-session/#the-chords-of-a-session). Only
a `Recording` with `spec.chords` has it. **When it is `False`, the tracks are not affected.** `Archived` is
about them.

| Reason | What to do |
| --- | --- |
| `ChordsSaved` | Nothing. The message has the path of the file and the name of the model. If it says that the `Job` can't use your model, check the files in the image of `spec.chords.model`. If it says that `session.yaml` doesn't list the file, use the same version of the recorder's image and the operator. |
| `ChordsPending`, `NamingChords` | Wait. The chords come after the tracks, and take some minutes for each hour of playing. If the markers change in that time, the `Job` starts again after they are written. |
| `InputNotRecorded` | The session has no track of a name in `spec.chords.inputs`. The message names it. The chords of the others are saved. Correct the name, or add the channel to `spec.channels`, for the next session. |
| `NothingRecorded` | The session has no audio, so it has no chords. |
| `NameConflict` | The archive has a `chords.yaml` that belongs to something else, or a track or `session.yaml` that isn't the session's any more. The message names the file. Move it away, or put the original back, and ask for [another `Job`](#the-files-arent-archived). |
| `Missing` | A track or `session.yaml` isn't in the archive any more. Put it back, and ask for another `Job`. |
| `SessionFileMissing` | Somebody deleted the archive's `Job` or its `ConfigMap` before the chords were done, and the session has takes of a `Song`. The operator doesn't write `session.yaml` from the `Song` by itself then, because it can have fewer takes now. If that is all right, add or change a marker in `spec.markers`. The operator then writes the takes that the `Song` has now, and names the chords. |
| `CopyFailed` | The archive doesn't answer, or can't take the file. The `Job` repeats by itself. |
| `JobFailed` | The `Job` ended without a report. The message has what Kubernetes says about it. It repeats by itself. |
| `ContainerWaiting` | The kubelet can't start the pod. If you set `spec.chords.model.image`, check that the image exists. |
| `CreateRefused` | The API server refused the `Job` or its pod. If the message says that the `Job` has no pod, `kubectl -n music describe job tuesday-practice-name-chords` shows why, such as a `ResourceQuota` that is used up, or a `PriorityClass` named `recorder-tuner` that is missing. For that one, apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |

It shares all other reasons with [the archive of the tracks](#the-files-arent-archived).

A name that is wrong is no fault that a condition can show. Correct it in the file.

## A deleted `Recording` doesn't go away

The operator holds it until its audio is archived, and the song's too. Fix what
`Archived` and `PlayAlongCaptured` say, or
[discard the audio](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session).
While the operator deletes the audio, the reason is `Discarding`.

### The outbox claim is gone

No `Job` can run without the outbox claim, and its audio is gone unless
you can restore the volume. The operator holds the `Recording` with the
reason `OutboxMissing`, so that you can decide. If you create the claim
again from the same volume, the archive continues.

If the audio is lost, set the annotation and delete the `Recording`. The
operator then lets it go at once:

```sh
kubectl -n music annotate recording tuesday-practice recording.liken.sh/discard-audio=true
kubectl -n music delete recording tuesday-practice
```

If the claim exists but its volume can't be mounted, for example because
its machine is off, the discard waits. The audio could still be there.

**If you delete a whole namespace, the audio in its outbox is lost.** The
operator can't archive it, because Kubernetes creates no `Job` in a
namespace that is being deleted. So it lets the `Recording`s go.

## The session ended by itself

The session of a [song in layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/) ends after
30 minutes in which nobody pressed a key or played. Its reason is `Disarmed`, and
the next take starts another one. Any other session ends by itself only at its time
limit.

`Capturing` is `False` with the reason `TimeLimitReached` when a session
has lasted for its `spec.maxDuration`, counted from the first sample. The
operator archives it like any other. It leaves `spec.armed` as it is, and a
session that has ended can't go on, so create another `Recording`, or press
the space bar.

A `Recording` that you write yourself has no limit unless you set one. One
that the space bar created has the limit of the `Recorder`, which is `12h`
unless you set another. To give a running session more time, change its
limit before it is reached:

```sh
kubectl -n music patch recording <name> --type=merge -p '{"spec":{"maxDuration":"16h"}}'
```

## The screen isn't ready

`ScreenReady` of a `Recorder` says whether the pod of its screen runs:

```sh
kubectl -n music describe recorder practice
```

| Reason | What to do |
| --- | --- |
| `Ready` | The pod runs. If the monitor is dark, see [The screen is dark or shows Unknown](#the-screen-is-dark-or-shows-unknown). |
| `NoScreen` | The `Recorder` has no `spec.screen`. That is fine if you only want its settings. |
| `ScreenStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting`. |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. Most often, no single machine has all three devices of the `ResourceClaimTemplate`, or another pod has the monitor or the keyboard. |
| `ContainerWaiting` | The kubelet can't start a container. The message has its reason, such as an image that it can't pull. If it has none, look at the `Event`s of the pod. A `ResourceClaimTemplate` without a request named `display`, `render`, or `keyboard` is a common cause. |
| `CreateRefused` | The API server refused an object of the screen, and the message has its answer. A `ResourceQuota` or an admission policy of the namespace is the usual cause. |
| `NameTaken` | An object that isn't the operator's has the name that the message gives. Delete it if nothing uses it, or give the `Recorder` another name. |
| `ScreenImageUnknown` | The operator's image is set by digest, so [set `SCREEN_IMAGE` too](https://liken.sh/recording/docs/guides/install/#choose-the-images-yourself). |

If the message of `ScreenStarting` says that the pod waits for a claim,
check that the `ResourceClaimTemplate` exists. The `Event`s of the pod have
the name that is missing:

```sh
kubectl -n music describe pod -l app.kubernetes.io/component=screen
```

### The screen shows no levels or no notes

A screen shows them between sessions only if the `Recorder` has
[`spec.live`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays).
Then the condition `LiveReady` says what is missing:

| Reason | What to do |
| --- | --- |
| `LiveReady` | Everything that the operator provides is there. If the levels are missing, check that the `Reachable` condition of the `Mixer` is `True`, and that a `NetworkPolicy` lets the screen's pod reach it on UDP port 10024. If the notes are missing, check that one lets the screen reach the listener. |
| `NoPorts` | No keyboard in `playedFrom` is there now. The listener starts when you plug one in. |
| `PortsMissing` | The screen shows notes, but not of the ports in the message. They are unplugged, or on another machine than the first one. One listener reads the ports of one machine. |
| `ListenerStarting` | Wait. If the pod of the listener stays in `ContainerCreating`, the reason becomes `ContainerWaiting`. |
| `Unschedulable`, `ContainerWaiting` | The listener's pod can't start. The message or an `Event` of the pod has the cause. Often [no virtual cable is free](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables). When the message begins with `The screen has no notes of the Sequencers`, it is about their listener, `practice-sequencer-listener`. The keyboards and the pads go on. |
| `NoFreeCable` | A `Sequencer` on the machine found no free virtual cable, so the listener of the sequencers gave its own back. The live view has no notes of them, and their names are bright while the clock runs. [Add a card](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables). |
| `SequencerStarting` | Wait. While a `Sequencer` on the machine starts, the listener takes no more virtual cables, so that the `Sequencer` gets one first. The message names it, and the ones without notes. If this stays, `kubectl describe` that `Sequencer`: its condition `Ready` says what it waits for. If you don't need it, delete it, and the notes of the others come back. |
| `CreateRefused`, `NameTaken` | As for the screen, above. |
| `AccessMissing` | The cluster has no `ClusterRoleBinding` named `recorder-live`. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. An image that is newer than the manifests is the usual cause. |

```sh
kubectl -n music describe pod -l 'app.kubernetes.io/component in (listener, sequencer-listener)'
```

If the monitor is dark and a key doesn't light it, the notes don't reach the
screen for one of these reasons. The space bar still works.

### The pads do nothing

[`spec.pads`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key)
lets the pads of a MIDI keyboard do what keys do. The condition `PadsReady` says
whether the listener reads them:

```sh
kubectl -n music get recorder practice -o jsonpath='{.status.conditions[?(@.type=="PadsReady")]}'
```

| Reason | What to do |
| --- | --- |
| `PadsReady` | The pod of the listener runs. If the screen says `the pads don't work`, there are three causes. A `NetworkPolicy` keeps the screen from the listener. The listener can't open the port: `kubectl -n music logs deploy/practice-listener` says why. Or the network between the two machines is too slow, and an answer takes more than a quarter of a second. If the screen doesn't say it, the pads send other notes or another channel than `spec.pads` has: [find their notes](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#find-the-notes-of-your-pads). |
| `PortNotFound` | No instrument of the `Studio` has a `playedFrom` with the name in `spec.pads.port`. Correct one of them. |
| `PortAmbiguous` | Several devices have that name, on different instruments. Give the one with the pads a name of its own in the `Studio`, and use it in `spec.pads.port`. |
| `PortsMissing` | The keyboard is off or unplugged. The pads work again when it is back. |
| `NoPorts` | The `Studio` doesn't exist, or nothing is known of its instruments yet. The message has the cause. |
| `ListenerStarting`, `Unschedulable`, `ContainerWaiting`, `CreateRefused`, `NameTaken` | As for the notes, above. |

A pad also does nothing when its key does nothing on the open page. Press `/` for the
list of the keys that do something now, with their pads. If the key works and the pad
doesn't, it is the mapping.

If a pad also plays a drum, or playing the drums starts a recording, the pads and a part
of the synthesizer have the same channel.
[Pads that play drums](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#pads-that-play-drums)
says how to separate them.

### The tuner shows no pitch

The screen shows a pitch only if the `Recorder` has
[`spec.tuner`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch).
Then the condition `TunerReady` says whether the tuner runs and can reach the sound:

| Reason | What to do |
| --- | --- |
| `TunerReady` | The tuner runs, and can reach the `Source` in the message. The operator can't see whether sound arrives, so read the grey sentence on the screen. |
| `NoPlayback` | The `Studio` has no `playback`, and the tuner reaches the sound only with [a claim for the `Sink` of one](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch). [Add an entry](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on). |
| `PlaybackNotFound`, `PlaybackNotReady`, `SourceNotReady` | As for [the parts of a song](#the-parts-of-a-song-dont-work), with the name in `tuner.playback`. Often the mixer is off. |
| `PlaybackOnAnotherNode` | The entry of `playback` is on another machine than the audio interface, so its PipeWire doesn't have the sound. Name an entry on the machine of the interface in `spec.tuner.playback`. |
| `NoSource` | The `Studio` has no `Source` now, or doesn't exist. Turn the mixer on and check its USB cable. If that isn't it, read the `Ready` condition of the `Studio`. |
| `InputNotFound` | `spec.tuner.inputs` has a name that the `Studio` doesn't have, or an instrument without `returns`. The message names it. Correct it in the `Recorder` or in the `Studio`. The tuner hears the other inputs meanwhile. |
| `InputNotRecorded` | `spec.tuner.inputs` has a channel that `spec.channels` leaves out, so the screen has no row for it. Record the channel, or take it out of the tuner's inputs. |
| `SeveralSources` | The inputs are on more than one audio interface, and one tuner hears one of them. The message names two channels. Leave the inputs of one interface in `spec.tuner.inputs`. The tuner hears nothing until then. |
| `TunerStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting` or `Unschedulable`. |
| `ContainerWaiting` | The kubelet can't start the container, and the message has its reason. |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. The tuner has a lower priority than a session, so on a full machine it waits. If the message is about a claim, another pod has the `Sink`, such as the tuner of a second `Recorder`: give that one [another entry of `playback`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#who-listens). |
| `StudioNotReady` | The tuner has no pod, or its pod waits, because the `Studio` isn't ready. The message says what is missing, such as that the mixer is off. A tuner that can still hear its inputs goes on. |
| `TunerUnreachable` | The machine of the tuner's pod doesn't answer. It has the audio interface, so no other machine can run the tuner. Turn the machine on, and check its network. |
| `CreateRefused`, `NameTaken` | As for the screen, above. If the message says that there is no `PriorityClass` named `recorder-tuner`, apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |

If the tuner can't listen, a grey sentence on the screen says "The
tuner can't hear the mixer, because", and then the cause. For an interface that
isn't a `Mixer`, it says "the audio interface". The tuner tries again by itself,
first after a second and later every minute. A session and the space bar don't
depend on it.

| The cause on the screen | What to do |
| --- | --- |
| its PipeWire client can't start, with an error | The machine has no threads or files left for the tuner. Look at what else runs there. |
| PipeWire doesn't answer | Look at the pod of `audio-operator` that runs PipeWire on the machine with the audio interface. |
| it is away. Turn it on and check its USB cable | Do that. If it doesn't help, read the `Ready` condition of the `Studio`. |
| no sound arrives from it | The tuner is connected, and nothing came for 5 seconds. Is the mixer on? |
| it has 2 channels, and the Studio names the channel 5 | Correct the channel numbers in the `Studio`. |

If the `Studio` isn't ready for 10 seconds, the line says "The tuner
isn't working" and why, such as that the mixer is off. The tuner starts by itself when
the `Studio` is ready.

It says the same with the message of `TunerReady` when the tuner's pod has been gone for
10 seconds. "Its pod doesn't answer" means that the pod runs and the screen can't read
it. A `NetworkPolicy` that
[doesn't let it](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders) is the usual cause.

The log of the tuner can say more:

```sh
kubectl -n music describe pod -l app.kubernetes.io/component=tuner
kubectl -n music logs deployment/practice-tuner
```

If the foot of the screen says nothing about the tuner:

- **Does the channel have a level during a session?** If not, check the cable,
  the gain, and the mute. A `Source` that is
  [muted](#the-source-is-muted-or-scaled) gives silence.
- **Is it a single note, for at least half a second?** Play one string, and let the others
  rest.
- **Does another player have the tuner?** It shows one input at a time,
  [the loudest](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#read-the-tuner). A
  channel with the same note as a louder one, or an octave of it, never gets
  it.
- **Does the tuner listen to it?** It hears the inputs in `spec.tuner.inputs`, and without that
  field every channel that the `Recorder` records.

If the note seems to be the wrong one, compare it at
[concert pitch](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch).

### No chords are found

The [chord finder](https://liken.sh/recording/docs/guides/show-the-chords/) listens to the inputs in
`spec.chords.inputs`, and doesn't run without that field. The condition `ChordsReady` says whether
it runs and may listen:

| Reason | What to do |
| --- | --- |
| `ChordsReady` | The chord finder runs, and has access to the `Source` in the message. If the message says that none of the inputs has sound, none runs, and the chords come from [the notes](https://liken.sh/recording/docs/guides/show-the-chords/#the-notes-of-a-midi-keyboard). The operator can't see whether `audio-api` answers, so read the log below. With [`chords.model`](https://liken.sh/recording/docs/guides/show-the-chords/#give-the-chord-finder-another-model), the message also says whether the chord finder uses that model, and what is wrong with the files if it can't. |
| `InputNotFound` | `spec.chords.inputs` has a name that the `Studio` doesn't have. The message names it. Correct it in the `Recorder`, or add it to the `Studio`. The chord finder hears the other inputs meanwhile. |
| `SeveralSources` | The inputs are on more than one audio interface. Leave the inputs of one in `spec.chords.inputs`. |
| `NoSource`, `StudioNotReady` | As for [the tuner](#the-tuner-shows-no-pitch), above. |
| `ChordsStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting` or `Unschedulable`. |
| `ChordsUnreachable` | The machine of the pod doesn't answer. Kubernetes starts another pod within a minute, if another machine has room. |
| `AccessMissing` | The `ClusterRole` or the `ClusterRoleBinding` named `recorder-tuner` is missing, or the operator may not read or change them. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. An image that is newer than the manifests is the usual cause. |
| `ContainerWaiting`, `Unschedulable`, `CreateRefused`, `NameTaken` | As for the tuner, above. The two share the `PriorityClass`. A `chords.model.image` that can't be pulled keeps the pod from starting too. |

If it is `True`, look at the log. It says why the chord finder can't hear the inputs:

```sh
kubectl -n music logs deployment/practice-chords
```

| In the log | What to do |
| --- | --- |
| `ca.crt`, and that there is no such file | The pod has no certificate authority for `audio-api`. [Install `audio-operator`](https://liken.sh/audio/docs/guides/install/) with its whole base. The kubelet adds the authority to the running pod after a minute or two. The second command below has to show one. |
| A certificate that is signed by an unknown authority | Compare the authorities that the second command below shows with the ones of `audio-api`. After a change of the authority, wait a minute or two. |
| `401 Unauthorized` | The kubelet renews the token by itself. If this stays, delete the pod of the chord finder, and read the log of `audio-api`. |
| `403 Forbidden` | The operator hasn't given it access to the sound yet. `ChordsReady` says what is missing. |
| `409 Conflict` | The audio interface is away. Turn it on and check its USB cable. |
| `this node already runs its limit of 4 taps` | All taps of the machine are taken. Each `Recorder` with `spec.chords.inputs` has one, and 4 is the default. Stop a program, or raise `CAPTURE_TAPS` of the `DaemonSet` `audio-capture`. |
| `sent nothing for too long` | The connection is open, and nothing came for 5 seconds. Is the mixer on? Look at the log of the `audio-capture` pod on its machine. |
| Another refusal of `audio-api` | The [guide of `audio-operator`](https://liken.sh/audio/docs/guides/listen/) lists the causes. |
| No answer, or a timeout | Check that `audio-api` runs, with the first command below, and that a `NetworkPolicy` lets the chord finder's pod [reach it](https://liken.sh/recording/docs/guides/install/#let-the-chord-finder-reach-audio-api-and-the-splitter). |

```sh
kubectl -n liken-system rollout status deployment/audio-api
kubectl get clustertrustbundles -l audio.liken.sh/api-ca=true
```

If it says that the splitter doesn't answer, nobody knows when you hear the song, so the state
has neither `now` nor `next`. `PlayAlongReady` says how the splitter is. If that is `True`, a
`NetworkPolicy` that
[doesn't let the chord finder reach it](https://liken.sh/recording/docs/guides/install/#let-the-chord-finder-reach-audio-api-and-the-splitter)
is the usual cause.

If the log says nothing:

- **Is the input loud enough?** Below about -60 dBFS, the chord finder hears a silence. Turn the
  input up at the mixer.
- **Does the line of the parts say `catching up`?** Then nobody knows when you hear the song
  either, and the chords come back with it.
- **Does another input have the line?** It has the chords of the first input in
  `spec.chords.inputs` that has any. Change the order.
- **Is there a chord to find?** A song with only drums and a voice has none, and in a dense mix
  the program is often not sure. It says nothing then, in place of a wrong name.

### A layer has no chords

[The chords of a song](https://liken.sh/recording/docs/guides/record-a-song-in-layers/#the-chords-of-the-song) come some
seconds after a take. If they don't:

- **Is the input in `spec.chords.inputs`?** The `Song` has the inputs of each take in
  `spec.takes`.
- **Does an earlier layer have chords?** The page shows those of the first layer from the top.
- **Is the session in the archive?** Only the takes of a session in the outbox get chords.
- **Can the pod use the outbox?** With the access mode `ReadWriteOncePod`, only one pod can have the
  claim, so the chord finder goes without it. With `ReadWriteOnce`, it has to run on the machine with
  the audio interface, and `ChordsReady` is `Unschedulable` when that one is full.
- **What does the log of the screen say?** It has a line for each take whose chords
  weren't found, with the reason:

```sh
kubectl -n music logs deployment/practice-screen -c control | grep chords
```

### The parts of a song don't work

The keys that take a part out of a song need
[`spec.playAlong`](https://liken.sh/recording/docs/guides/play-along/). Then the condition `PlayAlongReady`
of the `Recorder` says whether the splitter can split a song. Nothing here has an
effect on the space bar or a session.

| Reason | What to do |
| --- | --- |
| `PlayAlongReady` | The splitter works. Read the end of the message: it has the warnings of the `Studio`, such as a playback channel that the mixer mutes, the names in `without` that the model doesn't have, and why the key `S` can't mute the phone. |
| `BackingTrackNotFound` | The `Studio` has no backing track with the name in `playAlong.backingTrack`. [Add it](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-a-backing-track), or correct the name. |
| `BackingTrackNotReady` | The splitter can't hear the song, because the `Studio` can't find the channels of the backing track, or they aren't on the mixer of its `playback`. The message has the words of its `BackingTracksReady` condition, and [the guide of `studio-operator`](https://liken.sh/studio/docs/guides/describe-the-wiring/#when-the-backing-tracks-arent-ready) has every cause. |
| `NoPlayback` | The backing track has no `playback`, so the song can't come back to the mixer. [Add it](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-a-backing-track) to the `Studio`. |
| `PlaybackNotFound` | The `Studio` has no entry of `playback` with that name. [Add it](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on), or correct the name. |
| `PlaybackNotReady` | The `Studio` can't find a playback device for the entry, or nothing can claim it. The message has the words of its `PlaybackReady` condition. Often the mixer is off. [The guide of `studio-operator`](https://liken.sh/studio/docs/guides/describe-the-wiring/#when-the-playback-isnt-ready) has every cause. |
| `SourceNotReady` | The `Source` of the mixer has no PipeWire node now. Turn the mixer on and check its USB cable. If your `audio-operator` doesn't write `status.nodeName`, update it. |
| `StudioNotFound`, `StudioKindMissing`, `StudioNotReady` | As for [a session that waits](#the-session-waits-to-start). `StudioNotReady` is usually over in a moment, when `studio-operator` has read the last edit. |
| `SplitterStarting` | Wait. The pod starts, or the splitter loads the model. If the pod doesn't start, the reason becomes `ContainerWaiting`. |
| `ContainerWaiting` | The kubelet can't start the container, and the message has its reason. Often it can't pull the image of the model. Check `playAlong.model.image`, and that the cluster can reach the registry. An image volume needs Kubernetes 1.36 or newer. |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. Another pod can have the `Sink`, or the machine has too little memory left. |
| `SplitterFailed` | The splitter runs and can't split a song, and the message has its own words. If the image has no `model.json`, it [isn't a model](https://liken.sh/recording/docs/guides/play-along/#use-another-model). The log of the pod can say more. |
| `SplitterUnreachable` | The operator can't read the splitter's state. A `NetworkPolicy` that [doesn't let it](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-splitter) is the usual cause. |
| `SplitterImageUnknown` | The operator's image is set by digest, so [set `SPLITTER_IMAGE` too](https://liken.sh/recording/docs/guides/install/#choose-the-images-yourself). |
| `ScreenStarting` | The screen has no `ServiceAccount` yet, so the keys can't work. If that stays so, the [`ScreenReady` condition](#the-screen-isnt-ready) says why. |
| `AccessMissing` | The operator may not read `Role`s, so it can't let the keys change the `Recorder`. The song still plays. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |
| `CreateRefused`, `NameTaken` | As for the screen, above. |

```sh
kubectl -n music describe pod -l app.kubernetes.io/component=splitter
kubectl -n music logs deployment/practice-splitter
```

If `PlayAlongReady` is `True` and something is still wrong:

- **Nobody hears the song.** If the screen says `direct`, you should hear the phone
  itself, so look at the faders of its channels. Otherwise start the song on the
  phone, and wait 7 seconds. If the screen shows a level for the song, the sound
  leaves the computer, so look at the mixer: the playback channels have to take
  their sound from [USB](https://liken.sh/recording/docs/guides/play-along/#2-set-the-mixer), with the fader
  up. If the screen says that the mixer mutes them, press `S` twice, which ends that
  mute. If the screen shows no level, nothing arrives from the phone. Its USB tap may
  be after the mute.
- **The song comes some seconds late.** That is the split song. Press `S` to hear
  the phone itself.
- **There is no key `S`.** The `Mixer` doesn't report the mutes of the phone's
  channels. Look at its `status.inputs` and its `Reachable` condition.
- **`S` does nothing, and the foot of the screen says why.** Either the USB tap of
  the phone is after the mute, so
  [move it](https://liken.sh/studio/docs/guides/connect-a-mixer/#5-check-the-tap-points-before-you-record), or the mute didn't work. A mute has [faults of its
  own](https://liken.sh/studio/docs/guides/mute-an-input/).
- **You hear the phone and the split song at once.** The splitter has started since
  the screen last read the mutes of the `Mixer`, so nobody told it that the phone is
  open, and it splits the song. Mute the phone's channels on the mixer. Look at the
  `Reachable` condition of the `Mixer`. If that is `True`, apply the
  [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again.
- **A letter does nothing.** If the screen says `direct`, press `S` first. Look at
  the keys on the screen, because each model has its own. If the screen says "The splitter isn't responding", a
  `NetworkPolicy` can keep the screen from [reaching
  it](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-splitter).
  If nothing changes, the log of `control` has the answer of the API server:
  `kubectl -n music logs deployment/practice-screen -c control`.
- **A part comes back by itself.** There are two causes. A manifest that Flux or
  `kubectl apply` owns has `without`, so take it
  [out of the manifest](https://liken.sh/recording/docs/guides/play-along/#3-turn-it-on). Or somebody
  changed `without` with `kubectl` on a `Recorder` that Flux owns. Flux removes
  what `kubectl` wrote, unless the command has
  [`--field-manager=recording-operator-keys`](https://liken.sh/recording/docs/guides/play-along/#4-play).
- **The song stops again and again, and the screen says `catching up`.** The
  machine is too slow for the model, or another program needs its processors.

### The layers of a song don't work

With [`spec.layers`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), the operator runs the player, a pod that plays the earlier
layers of a [`Song`](https://liken.sh/recording/docs/reference/songs/) into the mixer. The condition
`LayersReady` of the `Recorder` says whether it works. Nothing here has an effect
on the space bar or a session.

| Reason | What to do |
| --- | --- |
| `LayersReady` | The player works. The end of the message says what else to look at: `layers.roundTrip` that nobody has measured, a key that can't mute an input of the mixer, or a warning of the `Studio`. |
| `ClocksDiffer` | The player would play on another audio interface than the one that the `Recorder` records from. Each has a clock of its own, so the layers would drift apart. Name an entry of the `Studio`'s `playback` in `layers.playback` that is on the mixer that you record. |
| `PlaybackNotFound`, `PlaybackNotReady`, `SourceNotReady` | As for [the parts of a song](#the-parts-of-a-song-dont-work), with the name in `layers.playback`. |
| `StudioNotFound`, `StudioKindMissing`, `StudioNotReady`, `SeveralSources`, and the other reasons about channels | As for [a session that waits](#the-session-waits-to-start). |
| `OutboxNotShared`, `ArchiveNotShared` | The claim has the access mode `ReadWriteOncePod`. The player would keep it from every session, so there is no player. Use a claim with another access mode, such as `ReadWriteOnce`. The operator looks again every minute. |
| `OutboxMissing`, `ArchiveMissing` | The claim doesn't exist. Create it, or correct the name in the `Recorder`. The operator looks again every minute. |
| `PlayerStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting` or `Unschedulable`. |
| `ContainerWaiting` | The kubelet can't start the container, and the message has its reason. |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. The player has a lower priority than a session, so on a full machine it waits. |
| `PlayerFailed` | The player runs and can't play, and the message has its own words. Often the mixer is off. |
| `PlayerUnreachable` | The operator can't read the player's state. A `NetworkPolicy` that [doesn't let it](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-player) is the usual cause. |
| `SongKindMissing` | The cluster has no `Song` kind. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |
| `AccessMissing` | The operator may not read `Song`s. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |
| `ScreenStarting` | The screen has no `ServiceAccount` yet, so its keys can't save a song. If that stays so, the [`ScreenReady` condition](#the-screen-isnt-ready) says why. |
| `CreateRefused`, `NameTaken` | As for the screen, above. If the message says that there is no `PriorityClass` named `recorder-player`, apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |

```sh
kubectl -n music describe pod -l app.kubernetes.io/component=player
kubectl -n music logs deployment/practice-player
```

If `LayersReady` is `True` and something is still wrong:

- **Nobody hears the layers.** Look at the mixer: the playback channels have to take
  their sound from [USB](https://liken.sh/recording/docs/guides/record-a-song-in-layers/#1-name-the-playback),
  with the fader up. If the mixer mutes them, the screen says so while a song plays.
- **One layer is silent.** Look for its mute, for a solo on another layer, and for a
  take that is thrown away. If there is none, its files are gone from the archive.
  The page doesn't say that.
- **A layer is late.** [Measure the round
  trip](https://liken.sh/recording/docs/guides/record-a-song-in-layers/#measure-the-round-trip).
- **A layer has the wrong sound.** Select it and press `I` until its row has the right
  input.
- **The page says "The player isn't responding".** A `NetworkPolicy` can keep the
  screen from [reaching
  it](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-player).
- **`enter` does nothing on Ready.** The screen can't read the `Song`s. Apply the
  [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again.

A key that [mutes an input](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#mute-an-input-of-the-mixer)
has faults of its own, and the foot of the screen says what is wrong.

### The MIDI clock doesn't start

With [`spec.clock`](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/), the operator runs the
conductor, a pod that sends a `MidiClock` at the speed of the mixer. The condition
`ClockReady` of the `Recorder` says whether somebody can start the clock. Nothing here
has an effect on the space bar or a session.

| Reason | What to do |
| --- | --- |
| `ClockReady` | The conductor waits for a start, or sends the clock. If a start does nothing, look at `status.clock`, below. |
| `MidiClockKindMissing` | The cluster has no `MidiClock` kind. Install [`midi-operator`](https://liken.sh/midi/docs/guides/install/), with a version that has it. |
| `MidiClockNotFound` | No `MidiClock` has the name in `clock.name`. [Create it](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#2-declare-the-clock), or correct the name. |
| `MidiClockNotReady` | The `MidiClock` isn't `Ready`, and the message has its own words. A clock that runs goes on. |
| `ClockOnAnotherNode` | The `MidiClock` and the mixer are on two machines. Set `spec.nodeName` of the `MidiClock` to the machine of the mixer. |
| `ClockSentElsewhere` | Another program sends this `MidiClock`, and only one can. The message says which one, as far as the operator knows. It is often `midi-operator` itself, when the `MidiClock` has `spec.internal.running`. |
| `PlaybackNotFound`, `PlaybackNotReady` | As for [the parts of a song](#the-parts-of-a-song-dont-work), with the name in `clock.playback`. Often the mixer is off. |
| `StudioNotFound`, `StudioKindMissing`, `StudioNotReady` | As for [a session that waits](#the-session-waits-to-start). |
| `ControlImageUnknown` | The operator's image is set by digest, so [set `CONTROL_IMAGE` too](https://liken.sh/recording/docs/guides/install/#choose-the-images-yourself). |
| `ConductorStarting` | Wait. If the pod doesn't start, the reason becomes `ContainerWaiting` or `Unschedulable`. |
| `ContainerWaiting` | The kubelet can't start a container of the pod, and the message has its reason. If it has none, the machine may have only one `snd_virmidi` card. A clock takes its cable from the second card on. Add cards with [the module parameter `snd_virmidi.enable`](https://liken.sh/midi/docs/guides/install/#load-the-midi-modules), and restart the machine. |
| `Unschedulable` | The scheduler can't place the pod, and the message is the scheduler's. The conductor has a lower priority than a session, so on a full machine it waits. |
| `ConductorUnreachable` | The operator can't read the conductor's state. A `NetworkPolicy` that [doesn't let it](https://liken.sh/recording/docs/guides/install/#let-the-operator-reach-the-conductor) is the usual cause. The clock can still start and stop. |
| `AccessMissing` | The operator may not read `MidiClock`s or `Role`s. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |
| `CreateRefused`, `NameTaken` | As for the screen, above. If the message says that there is no `PriorityClass` named `recorder-conductor`, apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the operator's version again. |

When `ClockReady` is `True` and the clock doesn't run, `status.clock.reason` says what
became of the last `startAt`. No reason means that somebody stopped the clock. It never
starts again by itself, so set a new `startAt` after you repair what is wrong.
`status.lastStart` keeps the reason while the conductor doesn't answer:

| Reason | What happened |
| --- | --- |
| `StartExpired` | The time was more than 10 seconds old when the conductor read it. |
| `StartTooEarly` | The time was more than 10 seconds in the future. The clock of the computer that wrote it is probably wrong. |
| `StartRefused` | The conductor can't use the time or the tempo, and the message says why. |
| `ConductorRestarted` | The program that sends the clock ended while the clock ran, or its pod was replaced, as after a restart of the machine. If the pod is the same one, its log has the cause: `kubectl -n music logs deployment/practice-conductor -c conductor --previous`. |
| `SinkMissing` | The mixer's playback gave no clock within 6 seconds. The message names what is missing. |
| `SinkLost` | The mixer went away, or stood still for more than half a second. |
| `DeviceFailed` | The virtual MIDI port didn't open, or refused a message. Look at the `midi-operator-node` pod of that machine. |
| `DeviceFull` | A program that follows the clock has stopped reading it, and the port is full. |
| `Late` | The machine gave the conductor no time for half a second. Something else uses all of its processors. The log of the container `conductor` says how late the ticks were at most, and whether they have realtime priority. They have it when the mixer's playback is claimed through a `DeviceClass` that [allows realtime priority](https://liken.sh/audio/docs/guides/install/#allow-realtime-priority). |
| `Ending` | The pod ended. |

```sh
kubectl -n music describe pod -l app.kubernetes.io/component=conductor
kubectl -n music logs deployment/practice-conductor --all-containers
```

### The drums or the click don't play

The rows of the `Sequencer`s and the key `J` are there with `spec.clock` of the `Recorder`.
[Play with a click and drums](https://liken.sh/recording/docs/guides/play-with-drums/#when-it-doesnt-play) has what
the screen says and what to do. Nothing here has an effect on the space bar or a session.

- **No row, and `J` says that nothing plays on the clock.** The screen reads the
  `Sequencer`s of its own namespace. Compare the `clock` in their `spec` with the name in
  `spec.clock` of the `Recorder`.
- **No row, and the screen's log says `the pod may not read them`.** The `Role` in the
  next point is missing or old. The rows come within two minutes after the access,
  without a restart.
- **A key does nothing, and the foot says that the API server refused it.** The operator
  gives the access in a `Role` named after the `Recorder`, such as `practice-clock-keys`.
  Without `midi-operator`, or with older manifests of this operator, it can't create it,
  and its log says why. Apply the [base](https://liken.sh/recording/docs/guides/install/#1-apply-the-base) of the
  operator's version again.
- **The screen says `playing` without a bar.** It can't reach the pod that sends the
  beat. A `NetworkPolicy` that denies incoming traffic in the namespace is the usual cause.
  The address is in `status.conductorAddress`.

### The screen is dark or shows Unknown

A screen that has shown Ready for 10 minutes
[goes dark](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#when-the-screen-goes-dark)
on purpose. A press of the space bar lights it, and also starts a
recording. To light it without one, set the time to zero, which applies at
once:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"screen":{"darkAfter":"0s"}}}'
```

If the screen stays dark, look at the pod. It has two containers, and each
one has a log. `control` reads the keyboard and the cluster, and `screen`
draws:

```sh
kubectl -n music logs deployment/practice-screen -c control
kubectl -n music logs deployment/practice-screen -c screen
```

- **Unknown, and "Can't reach the cluster".** The machine has no
  connection to the API server. A session that is running goes on without
  it. While the recorder still answers, the screen shows Recording, and says
  that the space bar can't stop the recording. When the connection is back, the
  screen can take up to a minute.
- **Unknown, and "The recorder isn't responding".** During a session, that is
  usually a `NetworkPolicy`.
  [Let the operator reach the recorders](https://liken.sh/recording/docs/guides/install/#3-let-the-operator-reach-the-recorders)
  has the rule for the screen.
- **Unknown, and "Lost contact with the recorder's controls".** The two
  containers of the pod don't understand each other, or `control` doesn't run.
  The log of `screen` says which, and the log of `control` says why.
- **Dark, also with `darkAfter: 0s`.** Look at the log of `screen`, and
  check that the `ResourceClaimTemplate` selects the monitor that you mean.
- **Dark, and `screen` ended with exit code 8.** The window showed an old
  picture, because the GPU device was lost or its driver hung. The program
  ends then, so that the screen can't say Ready while a session runs. The
  monitor stays dark until the container runs again. `kubectl describe pod`
  shows the exit code under `Last State`.

### The screen never goes dark

It stays lit while it has something to say. Read the screen: a message in
amber, such as that the mixer is off, or a session that is still being
saved, isn't saved yet, or couldn't be saved, keeps it lit until that is over. So
does `darkAfter: 0s`. With `spec.live` or `spec.tuner`,
[sound in the room](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#when-the-screen-goes-dark)
starts the time again.

### The screen says that a session isn't saved

The screen names the session by its directory in the archive. Find its
`Recording`:

```sh
kubectl -n music get recordings -o custom-columns=NAME:.metadata.name,DIRECTORY:.status.archive.directory
```

Then look up the reason of its `Archived` condition in
[The files aren't archived](#the-files-arent-archived). The screen shows the
session until its files are archived, or until you delete the `Recording` with
the [discard annotation](https://liken.sh/recording/docs/guides/record-a-session/#delete-a-session).
Several sessions can be in this state. The screen shows the last session and
one older one. `kubectl -n music get recordings` shows them all, with `False`
under `ARCHIVED`.

### The screen shows Not ready

The space bar can't start a session, and the screen says why. A press creates
no `Recording`, so nothing starts by itself later.

- **The audio interface isn't available.** Turn the mixer on and check its USB
  cable. A `Studio` with several interfaces needs all of them, and the screen
  names the entry of `spec.sources` that is away. If the screen doesn't
  change, read the `Ready` condition of the `Studio`:

  ```sh
  kubectl -n music describe studio practice-room
  ```

  [Describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready)
  explains its reasons. If the mixer was off when the machine's
  `audio-operator` pod started, restart that pod.
- **Another reason.** It is about the `Studio` or the `Recorder`, and
  [The session waits to start](#the-session-waits-to-start) says what to do.
  Edit the `Recorder` where that table says to create another `Recording`.

### The screen stays on Starting

At its foot, the screen shows what the session waits for, such as a
`Source` that is [muted](#the-source-is-muted-or-scaled). The session starts by
itself when that is over. To prevent that, press the space bar again.

If the message is "Waiting for the recording to start", the operator hasn't picked up
the session yet. Check that
`recording-operator` runs, and read its log:

```sh
kubectl -n liken-system rollout status deployment/recording-operator
kubectl -n liken-system logs deployment/recording-operator
```

### The space bar does nothing

The screen says why when it knows. After a press that failed, it says
"That didn't go through" or "That didn't work" for 30 seconds, and you can press again.
The log of `control` has the cause. "No keyboard found" means that the keyboard of the claim is
unplugged or can't be read. If the screen says nothing:

- **Is it the right keyboard?** Only the one in the claim works.
- **Did you press twice?** The key does nothing for a second after a press.
- **Does the screen show Stopping?** The key works again when it shows Ready.
- **Does the log of `control` have the press?** Each press that counted has
  a line there with the `Recording` that it created or ended.

## The operator ignores a `Recording`

If the operator can't read a `Recording`, it does nothing for it, and the
conditions stay as they were. It posts an `Event` with the reason
`Unreadable`, whose message has the field:

```sh
kubectl -n music events --for recording/tuesday-practice
```

The resource definition refuses the values that cause this, so check that
the definition and the operator have the same version. Then correct the
field. The other sessions aren't affected.
