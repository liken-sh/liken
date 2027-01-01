---
title: Recording
weight: 10
toc: true
---

<!-- Generated from deploy/recordings-crd.yaml by crdref. Do not edit. -->

# `Recording`

One session of a studio. While it is armed, every channel that it selects is recorded to its own file. After it ends, the operator moves the files to the archive. The object stays as the record of the session. The guide [Record a session](/docs/guides/record-a-session/) follows one from start to end.

## spec

What to record and where to keep it. After you create the object, you can change only `armed`, `markers`, and `maxDuration`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--studio"></span>`studio` | string | yes | The name of a [`Studio`](https://liken.sh/studio/docs/reference/studios/) in the same namespace. The operator copies its wiring once, into `status.snapshot`, so you can edit the `Studio` during the session. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spec--armed"></span>`armed` | boolean | no | Whether the session lasts. Set it to `false` to end the session and archive it. It can't go back to `true`. A deletion ends the session too, and so does `maxDuration`, which leaves `armed` as it is. Default: `true`. |
| <span id="spec--channels"></span>`channels` | [object](#specchannels) | no | The channels to record. If you leave it out, the session records every channel that the `Studio` names. All of the channels must be on one audio interface. |
| <span id="spec--outbox"></span>`outbox` | [object](#specoutbox) | yes | Where the recorder writes during the session. Use a disk of the machine that has the audio interface, so that a network failure doesn't interrupt the recording, and a filesystem that the kubelet doesn't use. The guide [Install the operator](/docs/guides/install/#2-create-the-outbox-and-the-archive) explains why. If you delete this claim, you lose the audio that isn't archived yet. |
| <span id="spec--archive"></span>`archive` | [object](#specarchive) | yes | Where the finished files go. It can be the same claim as `outbox`. |
| <span id="spec--timezone"></span>`timeZone` | string | no | The IANA name of the time zone for the date and time in the archive directory, such as `America/New_York`. If you leave it out, the operator uses UTC. |
| <span id="spec--maxduration"></span>`maxDuration` | string | no | How long the session can last, such as `12h` or `1h30m`. It counts from the first sample. When the time has passed, the operator ends the session as if you had disarmed it, and `Capturing` has the reason `TimeLimitReached`. You can change it until then. If you leave it out, or set it to `0s`, the session lasts until you end it. Pattern: `^([0-9]{1,5}h)?([0-9]{1,5}m)?([0-9]{1,5}s)?$`. |
| <span id="spec--markers"></span>`markers` | [\[\]object](#specmarkers) | no | Names for moments of the session. You can add, change, and remove them at any time, and also after the session. The archive's `session.yaml` has each one with its position in the audio. |
| <span id="spec--playalong"></span>`playAlong` | [object](#specplayalong) | no | The song that you play along to. The session then saves it too, with each of its parts, in the directory `play-along` beside the tracks. The key that starts a session sets this field when the `Recorder` splits a song. If you leave it out, the session saves its own channels only. |
| <span id="spec--song"></span>`song` | string | no | The name of a [`Song`](/docs/reference/songs/) in the same namespace that the session records takes for. The keys on the screen set it. A session like that goes on between the takes, and ends after 30 minutes in which nobody played and nobody pressed a key. It can't have `playAlong`. If you leave it out, only a person or `maxDuration` ends the session. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spec--clock"></span>`clock` | [object](#specclock) | no | The MIDI clock that you play to. `status.tempo` then says where in the files its bars begin. The key that starts a session sets this field when the `Recorder` has `spec.clock`, and a take of a song doesn't, because it follows the song's click. The session never waits for the clock, and never starts or stops it. If you leave it out, the session knows no tempo. |
| <span id="spec--chords"></span>`chords` | [object](#specchords) | no | Saves the names of the chords that somebody played. After the archive has the session, one more `Job` finds them in the tracks and writes `chords.yaml` beside `session.yaml`, with the place of each chord in the files. The key that starts a session copies `inputs` and `model` from `spec.chords` of the `Recorder`, and later edits there change nothing here. It works without a screen and without a `Recorder` too. The audio never waits for the chords, and the condition `ChordsSaved` says how it went. If you leave it out, the session has no chords. See [The chords of a session](/docs/guides/record-a-session/#the-chords-of-a-session). |

### spec.channels

The channels to record. If you leave it out, the session records every channel that the `Studio` names. All of the channels must be on one audio interface.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchannels--include"></span>`include` | []string | no | Names of channels and groups of the `Studio`. A group selects all of its channels. If you leave it out, it selects every channel. |
| <span id="specchannels--exclude"></span>`exclude` | []string | no | Names of channels and groups to leave out. It applies after `include`. |

### spec.outbox

Where the recorder writes during the session. Use a disk of the machine that has the audio interface, so that a network failure doesn't interrupt the recording, and a filesystem that the kubelet doesn't use. The guide [Install the operator](/docs/guides/install/#2-create-the-outbox-and-the-archive) explains why. If you delete this claim, you lose the audio that isn't archived yet.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specoutbox--claimname"></span>`claimName` | string | yes | The name of a `PersistentVolumeClaim` in the same namespace. Many `Recording`s can use one claim, because each has its own directory in it. |

### spec.archive

Where the finished files go. It can be the same claim as `outbox`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specarchive--claimname"></span>`claimName` | string | yes | The name of a `PersistentVolumeClaim` in the same namespace. It must accept writes from user and group 1000. |

### spec.markers[]

Names for moments of the session. You can add, change, and remove them at any time, and also after the session. The archive's `session.yaml` has each one with its position in the audio.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specmarkers--time"></span>`time` | string | yes | The moment, in RFC 3339 with an uppercase `T` and `Z`, such as `2026-12-22T00:42:10Z` or `2026-12-21T19:42:10-05:00`. Pattern: `^[0-9]{4}-(0[1-9]\|1[0-2])-(0[1-9]\|[12][0-9]\|3[01])T([01][0-9]\|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z\|[+-]([01][0-9]\|2[0-3]):[0-5][0-9])$`. |
| <span id="specmarkers--label"></span>`label` | string | yes | What happened then. |

### spec.playAlong

The song that you play along to. The session then saves it too, with each of its parts, in the directory `play-along` beside the tracks. The key that starts a session sets this field when the `Recorder` splits a song. If you leave it out, the session saves its own channels only.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayalong--recorder"></span>`recorder` | string | yes | The name of a [`Recorder`](/docs/reference/recorders/) in the same namespace that has `spec.playAlong`. If its splitter isn't ready when the session starts, the session starts without the song, and the condition `PlayAlongCaptured` says so. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

### spec.clock

The MIDI clock that you play to. `status.tempo` then says where in the files its bars begin. The key that starts a session sets this field when the `Recorder` has `spec.clock`, and a take of a song doesn't, because it follows the song's click. The session never waits for the clock, and never starts or stops it. If you leave it out, the session knows no tempo.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclock--recorder"></span>`recorder` | string | yes | The name of a [`Recorder`](/docs/reference/recorders/) in the same namespace that has `spec.clock`. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

### spec.chords

Saves the names of the chords that somebody played. After the archive has the session, one more `Job` finds them in the tracks and writes `chords.yaml` beside `session.yaml`, with the place of each chord in the files. The key that starts a session copies `inputs` and `model` from `spec.chords` of the `Recorder`, and later edits there change nothing here. It works without a screen and without a `Recorder` too. The audio never waits for the chords, and the condition `ChordsSaved` says how it went. If you leave it out, the session has no chords. See [The chords of a session](/docs/guides/record-a-session/#the-chords-of-a-session).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchords--inputs"></span>`inputs` | []string | yes | Whose chords to save, by the names of the `Studio`: a channel, a group, an instrument, or a backing track. A name that is several of these is the first of them in this order. The tracks of one name, such as the `returns` of an instrument, are one sound. The chords come from the sound in the tracks, also for an instrument whose notes the session saves. With a name that the session has no track of, the others are saved, and the condition `ChordsSaved` is `False` and names it. |
| <span id="specchords--model"></span>`model` | [object](#specchordsmodel) | no | Another model of how chords sound, a small neural net. If you leave it out, the `Job` uses the operator's own. |

#### spec.chords.model

Another model of how chords sound, a small neural net. If you leave it out, the `Job` uses the operator's own.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchordsmodel--image"></span>`image` | string | no | An image that has only files: `model.json` and the weights of the net, such as `registry.example.com/chords:1`. The `Job` mounts it as a volume. With files that it can't use, it takes its own net, and the message of `ChordsSaved` says why. |

## status

How the session is going. The operator writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--phase"></span>`phase` | string | no | A summary of the session. `Pending` means that no audio has been recorded yet. `Recording` means that the session has audio and hasn't ended, even while `Capturing` is `False`. `Archiving` means that the session has ended, and that the archive doesn't have everything yet. `Finished` means that it does. One of: `Pending`, `Recording`, `Archiving`, `Finished`. |
| <span id="status--startedat"></span>`startedAt` | string | no | The time of the first sample. It stays the same when the recorder loses the first part of the session. Absent until there is audio. |
| <span id="status--endedat"></span>`endedAt` | string | no | When the operator ended the session, after you disarmed or deleted the `Recording`, or at its `maxDuration`. Absent while the session lasts, and for one that ended before the operator chose an audio interface. |
| <span id="status--gaps"></span>`gaps` | integer | no | How many times audio was lost. The tracks have silence of the same length there. Absent until there is audio. |
| <span id="status--length"></span>`length` | string | no | How long each track is, such as `2h3m11s`. Compare it with how long you played, because `Continuous` doesn't cover audio that is missing at the end. Absent until the session is archived. |
| <span id="status--samplerate"></span>`sampleRate` | integer | no | The sample rate of the tracks, in Hz. Absent until there is audio. |
| <span id="status--frames"></span>`frames` | integer | no | How many samples each track has. Absent until the session ends. Until the archive has the session, it can be some seconds too low. |
| <span id="status--tempo"></span>`tempo` | [\[\]object](#statustempo) | no | The tempo and the meter of the clock in `spec.clock`, and where they are in the files. The first entry is the first bar that begins in the files, also when somebody started the clock before the session. Each other entry is another start of the clock, or a beat from which on the tempo or the meter was another one. A count-in that waits for the first chord of a loop has no entry. An entry with the tempo and the start of the one before says that the bars are some milliseconds away from there on, because the interface was silent for a moment. The bars go on from each entry until its `endFrame` or the next entry. A session with one tempo and one start opens on the screen as a song with bars. Absent when no bar began, when the clock is on another machine than the session's recorder, when the operator couldn't ask the clock in time, and when nobody can tell any more where the tempo changed. It has the first 1000 entries. |
| <span id="status--snapshot"></span>`snapshot` | [object](#statussnapshot) | no | The wiring of the `Studio` when the operator chose the session's audio interface. The whole session uses it. |
| <span id="status--recorder"></span>`recorder` | string | no | How far the recorder's pod got. `Created` means that the operator created the pod, or is about to, and hasn't seen it run. `Started` means that it ran, so the outbox can have audio. Absent when no pod exists and none ever ran. One of: `Created`, `Started`. |
| <span id="status--recorderaddress"></span>`recorderAddress` | string | no | Where the recorder serves its state and its levels, such as `10.42.0.17:8080`. Absent while no pod of the recorder runs. |
| <span id="status--recorderports"></span>`recorderPorts` | []string | no | The MIDI ports that this recorder has. Each entry is the `request` of a port in `snapshot.instruments`. A port that wasn't there when the recorder started isn't in the list, and its notes aren't saved. Absent when the recorder has no MIDI port, and while no pod of the recorder runs. |
| <span id="status--archive"></span>`archive` | [object](#statusarchive) | no | The progress of the archive. |
| <span id="status--playalong"></span>`playAlong` | [object](#statusplayalong) | no | How the recording of the song is going. The condition `PlayAlongCaptured` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`. |
| <span id="status--pods"></span>`pods` | [object](#statuspods) | no | How the recording of the notes that `Sequencer`s play is going. The condition `PodsCaptured` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`. Absent for a session without a clock, and until a `Sequencer` follows it. |
| <span id="status--chords"></span>`chords` | [object](#statuschords) | no | How it goes with the chords of the session. The condition `ChordsSaved` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`. Absent for a session without `spec.chords`, and until its `Job` ended. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Capturing` is `True` while the interface's audio is being saved as it arrives. It is `False` when the session waits, when the audio stops, and when the `Source` is muted or not at 100%. It is `Unknown` when the operator can't reach the recorder. `Continuous` is `True` while the recording has no gaps up to its last sample, and `False` when the recorder lost audio that it had saved. `Archived` is `True` when the archive has every file and the current markers. `PlayAlongCaptured` is only about the song that you play along to: it is `True` while the song is being saved, and after the archive has it. `PodsCaptured` is the same for the notes of the `Sequencer`s. `ChordsSaved` is `True` when the archive has the chords of every input in `spec.chords`, and absent without that field. The guide [Troubleshoot a session](/docs/guides/troubleshoot/) explains the reasons. |

### status.tempo[]

The tempo and the meter of the clock in `spec.clock`, and where they are in the files. The first entry is the first bar that begins in the files, also when somebody started the clock before the session. Each other entry is another start of the clock, or a beat from which on the tempo or the meter was another one. A count-in that waits for the first chord of a loop has no entry. An entry with the tempo and the start of the one before says that the bars are some milliseconds away from there on, because the interface was silent for a moment. The bars go on from each entry until its `endFrame` or the next entry. A session with one tempo and one start opens on the screen as a song with bars. Absent when no bar began, when the clock is on another machine than the session's recorder, when the operator couldn't ask the clock in time, and when nobody can tell any more where the tempo changed. It has the first 1000 entries.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustempo--frame"></span>`frame` | integer | yes | The place of the beat in the files, in samples from their start. It is where the clock was, and the sound of an instrument that follows it is some milliseconds later. |
| <span id="statustempo--beatsperminute"></span>`beatsPerMinute` | number | yes | The tempo, in beats of the meter, so it counts eighths in 6/8. |
| <span id="statustempo--beats"></span>`beats` | integer | yes | How many beats a bar has, the upper number of the meter. |
| <span id="statustempo--unit"></span>`unit` | integer | yes | The note that is one beat, the lower number of the meter. |
| <span id="statustempo--startat"></span>`startAt` | string | yes | Which start of the clock it was: the `spec.clock.startAt` of the `Recorder` then. |
| <span id="statustempo--bar"></span>`bar` | integer | yes | The number of the bar since that start. The bar of the count-in is 0. |
| <span id="statustempo--beat"></span>`beat` | integer | yes | The beat of that bar, counted from 1. |
| <span id="statustempo--endframe"></span>`endFrame` | integer | no | The place at which the clock stopped. Only the last entry of a start has it. No beat is at it or later. Absent when another entry of the same start follows, while the clock runs, and when the clock ran until the end of the files or its program ended without a word. |

### status.snapshot

The wiring of the `Studio` when the operator chose the session's audio interface. The whole session uses it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshot--takenat"></span>`takenAt` | string | yes | When the operator copied the wiring. If several `Recording`s want one interface, the one with the earliest time has it. |
| <span id="statussnapshot--source"></span>`source` | string | yes | The [`Source`](https://liken.sh/audio/docs/reference/sources/) that the session records from. |
| <span id="statussnapshot--class"></span>`class` | string | yes | The `DeviceClass` that the session's `ResourceClaim` requests. |
| <span id="statussnapshot--selector"></span>`selector` | string | yes | The CEL selector of the `Studio` for the interface. |
| <span id="statussnapshot--mixer"></span>`mixer` | string | no | The `Mixer` of the interface. Absent for an interface that isn't a `Mixer`. |
| <span id="statussnapshot--tracks"></span>`tracks` | [\[\]object](#statussnapshottracks) | yes | The channels that the session records. Each one becomes `<name>.wav`. |
| <span id="statussnapshot--channels"></span>`channels` | [\[\]object](#statussnapshotchannels) | yes | Every named channel of the interface, also the ones that the session leaves out. |
| <span id="statussnapshot--groups"></span>`groups` | [\[\]object](#statussnapshotgroups) | no | The groups of the `Studio`. |
| <span id="statussnapshot--instruments"></span>`instruments` | [\[\]object](#statussnapshotinstruments) | no | The instruments of the `Studio`, whose notes the session saves as MIDI files beside the audio. Absent when the `Studio` has none. |
| <span id="statussnapshot--playalong"></span>`playAlong` | [object](#statussnapshotplayalong) | no | Where the song comes from. Absent when the session doesn't save one. |
| <span id="statussnapshot--chords"></span>`chords` | [\[\]object](#statussnapshotchords) | no | The inputs of `spec.chords`, in their order. Absent when the session saves no chords. |

#### status.snapshot.tracks[]

The channels that the session records. Each one becomes `<name>.wav`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshottracks--number"></span>`number` | integer | yes | The channel of the interface, counted from 1. |
| <span id="statussnapshottracks--name"></span>`name` | string | yes | The name of the channel. |
| <span id="statussnapshottracks--tap"></span>`tap` | string | no | Where the mixer takes the signal, in the mixer's own notation. Absent for an interface that isn't a `Mixer`. |

#### status.snapshot.channels[]

Every named channel of the interface, also the ones that the session leaves out.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotchannels--number"></span>`number` | integer | yes | The channel of the interface, counted from 1. |
| <span id="statussnapshotchannels--name"></span>`name` | string | yes | The name of the channel. |

#### status.snapshot.groups[]

The groups of the `Studio`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotgroups--name"></span>`name` | string | yes | The name of the group. |
| <span id="statussnapshotgroups--members"></span>`members` | []string | yes | The channels and groups in it. |

#### status.snapshot.instruments[]

The instruments of the `Studio`, whose notes the session saves as MIDI files beside the audio. Absent when the `Studio` has none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotinstruments--name"></span>`name` | string | yes | The name of the instrument. Its notes become `<name>.mid`. |
| <span id="statussnapshotinstruments--synthesizer"></span>`synthesizer` | string | no | The [`Synthesizer`](https://liken.sh/midi/docs/reference/synthesizers/) of the instrument, if the `Studio` names one. |
| <span id="statussnapshotinstruments--returns"></span>`returns` | []string | no | The tracks of the session that have the instrument's sound. |
| <span id="statussnapshotinstruments--ports"></span>`ports` | [\[\]object](#statussnapshotinstrumentsports) | no | The MIDI ports whose notes the session saves. The condition `NotesCaptured` says which of them the recorder has. |
| <span id="statussnapshotinstruments--parts"></span>`parts` | [\[\]object](#statussnapshotinstrumentsparts) | no | What each MIDI channel played when the session started, for the names of the tracks in the MIDI file. Absent when the `Synthesizer` didn't answer. |

#### status.snapshot.instruments[].ports[]

The MIDI ports whose notes the session saves. The condition `NotesCaptured` says which of them the recorder has.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotinstrumentsports--name"></span>`name` | string | yes | The name of the port in the `Studio`. |
| <span id="statussnapshotinstrumentsports--role"></span>`role` | string | yes | `PlayedFrom` for a keyboard that plays the instrument, or `Out` for what the instrument itself sends. |
| <span id="statussnapshotinstrumentsports--request"></span>`request` | string | yes | The name of the port's request in the `ResourceClaim`. |
| <span id="statussnapshotinstrumentsports--class"></span>`class` | string | yes | The `DeviceClass` that the request names. |
| <span id="statussnapshotinstrumentsports--selector"></span>`selector` | string | yes | The CEL selector of the port. |

#### status.snapshot.instruments[].parts[]

What each MIDI channel played when the session started, for the names of the tracks in the MIDI file. Absent when the `Synthesizer` didn't answer.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotinstrumentsparts--number"></span>`number` | integer | yes | The part, counted from 1. |
| <span id="statussnapshotinstrumentsparts--channel"></span>`channel` | integer | yes | The MIDI channel, from 1 to 16. |
| <span id="statussnapshotinstrumentsparts--patch"></span>`patch` | string | yes | The name of the patch or the rhythm set. |

#### status.snapshot.playAlong

Where the song comes from. Absent when the session doesn't save one.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotplayalong--model"></span>`model` | string | yes | The name of the model that splits the song. |
| <span id="statussnapshotplayalong--node"></span>`node` | string | yes | The PipeWire node that carries the song and its parts. |
| <span id="statussnapshotplayalong--resourceclaimname"></span>`resourceClaimName` | string | yes | The splitter's `ResourceClaim`. The pod that saves the song uses it too. |
| <span id="statussnapshotplayalong--parts"></span>`parts` | []string | yes | The parts of the song, in the order of the node's channels. Each one becomes `<name>-left.wav` and `<name>-right.wav`. The whole song becomes `song-left.wav` and `song-right.wav`. |

#### status.snapshot.chords[]

The inputs of `spec.chords`, in their order. Absent when the session saves no chords.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussnapshotchords--name"></span>`name` | string | yes | The name in `spec.chords.inputs`. |
| <span id="statussnapshotchords--tracks"></span>`tracks` | []string | no | The tracks that have its sound. Absent when the session records none of its channels, or when the `Studio` doesn't have the name. |

### status.archive

The progress of the archive.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusarchive--directory"></span>`directory` | string | no | The session's directory in the archive claim, such as `practice-room/2026-12-21-1915`. Absent for a session that recorded nothing. |
| <span id="statusarchive--markers"></span>`markers` | string | no | The SHA-256 hash of the markers in `session.yaml`. It is absent until every file is archived. |
| <span id="statusarchive--job"></span>`job` | string | no | The UID of the last `Job` whose result is in this status. |
| <span id="statusarchive--failure"></span>`failure` | [object](#statusarchivefailure) | no | The last failed `Job`. Absent after a `Job` succeeds. |

#### status.archive.failure

The last failed `Job`. Absent after a `Job` succeeds.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusarchivefailure--command"></span>`command` | string | yes | What the `Job` was doing. One of: `archive`, `discard`. |
| <span id="statusarchivefailure--reason"></span>`reason` | string | yes | The reason of the failure, which is also the reason of the `Archived` condition. |
| <span id="statusarchivefailure--message"></span>`message` | string | yes | What went wrong. |
| <span id="statusarchivefailure--attempts"></span>`attempts` | integer | yes | How many `Job`s failed in a row. |
| <span id="statusarchivefailure--retryat"></span>`retryAt` | string | no | When the next `Job` starts. Absent for a failure that you have to fix first. Set the annotation `recording.liken.sh/retry-archive` after that. |

### status.playAlong

How the recording of the song is going. The condition `PlayAlongCaptured` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalong--without"></span>`without` | [\[\]object](#statusplayalongwithout) | no | Which parts nobody heard during the session. Each entry lasts until the time of the next one, and the first one is from when the session started. A choice that lasted less than 2 seconds isn't here. It has the first 1000 changes. |
| <span id="statusplayalong--recorder"></span>`recorder` | string | no | How far the pod got that saves the song, with the same values as `status.recorder`. Absent when no pod exists and none ever ran. One of: `Created`, `Started`. |
| <span id="statusplayalong--startedat"></span>`startedAt` | string | no | The time of the first sample of the song's files. They start with the session's tracks. Absent until there is audio. |
| <span id="statusplayalong--archive"></span>`archive` | [object](#statusplayalongarchive) | no | The progress of the song's archive. It starts after the archive has the session. |

#### status.playAlong.without[]

Which parts nobody heard during the session. Each entry lasts until the time of the next one, and the first one is from when the session started. A choice that lasted less than 2 seconds isn't here. It has the first 1000 changes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalongwithout--time"></span>`time` | string | yes | When somebody chose these parts. |
| <span id="statusplayalongwithout--parts"></span>`parts` | []string | yes | The parts that were out. An empty list means that the whole song played. |

#### status.playAlong.archive

The progress of the song's archive. It starts after the archive has the session.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalongarchive--directory"></span>`directory` | string | no | The song's directory in the archive claim, such as `practice-room/2026-12-21-1915/play-along`. Absent when nothing of the song was recorded. |
| <span id="statusplayalongarchive--markers"></span>`markers` | string | no | The SHA-256 hash of the session's markers when the song was archived. The song's `session.yaml` doesn't have them. Absent until every file is archived. |
| <span id="statusplayalongarchive--job"></span>`job` | string | no | The UID of the last `Job` whose result is in this status. |
| <span id="statusplayalongarchive--failure"></span>`failure` | [object](#statusplayalongarchivefailure) | no | The last failed `Job`. Absent after a `Job` succeeds. |

#### status.playAlong.archive.failure

The last failed `Job`. Absent after a `Job` succeeds.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalongarchivefailure--command"></span>`command` | string | yes | What the `Job` was doing. One of: `archive`, `discard`. |
| <span id="statusplayalongarchivefailure--reason"></span>`reason` | string | yes | The reason of the failure, which is also the reason of the `PlayAlongCaptured` condition. |
| <span id="statusplayalongarchivefailure--message"></span>`message` | string | yes | What went wrong. |
| <span id="statusplayalongarchivefailure--attempts"></span>`attempts` | integer | yes | How many `Job`s failed in a row. |
| <span id="statusplayalongarchivefailure--retryat"></span>`retryAt` | string | no | When the next `Job` starts. Absent for a failure that you have to fix first. Set the annotation `recording.liken.sh/retry-archive` after that. |

### status.pods

How the recording of the notes that `Sequencer`s play is going. The condition `PodsCaptured` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`. Absent for a session without a clock, and until a `Sequencer` follows it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspods--sequencers"></span>`sequencers` | []string | no | The `Sequencer`s whose notes the session saves, each in `<name>.mid`. They are the ones that followed the clock when the first of them was there, after the session had audio. One that comes later isn't saved. |
| <span id="statuspods--resourceclaimname"></span>`resourceClaimName` | string | no | The conductor's `ResourceClaim` for the `Sink`. The pod that saves the notes uses it too, for the clock of the mixer. |
| <span id="statuspods--recorder"></span>`recorder` | string | no | How far the pod got that saves the notes, with the same values as `status.recorder`. Absent when no pod exists and none ever ran. One of: `Created`, `Started`. |
| <span id="statuspods--startedat"></span>`startedAt` | string | no | The time at which the files begin, which is the first sample of the session's tracks. Absent until the pod listens. |
| <span id="statuspods--archive"></span>`archive` | [object](#statuspodsarchive) | no | The progress of the notes' archive. It starts after the archive has the session. |

#### status.pods.archive

The progress of the notes' archive. It starts after the archive has the session.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspodsarchive--directory"></span>`directory` | string | no | The directory in the archive claim, such as `practice-room/2026-12-21-1915/pods`. Absent when nothing was recorded. |
| <span id="statuspodsarchive--markers"></span>`markers` | string | no | The SHA-256 hash of the session's markers when the notes were archived. Their `session.yaml` doesn't have them. Absent until every file is archived. |
| <span id="statuspodsarchive--job"></span>`job` | string | no | The UID of the last `Job` whose result is in this status. |
| <span id="statuspodsarchive--failure"></span>`failure` | [object](#statuspodsarchivefailure) | no | The last failed `Job`. Absent after a `Job` succeeds. |

#### status.pods.archive.failure

The last failed `Job`. Absent after a `Job` succeeds.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspodsarchivefailure--command"></span>`command` | string | yes | What the `Job` was doing. One of: `archive`, `discard`. |
| <span id="statuspodsarchivefailure--reason"></span>`reason` | string | yes | The reason of the failure, which is also the reason of the `PodsCaptured` condition. |
| <span id="statuspodsarchivefailure--message"></span>`message` | string | yes | What went wrong. |
| <span id="statuspodsarchivefailure--attempts"></span>`attempts` | integer | yes | How many `Job`s failed in a row. |
| <span id="statuspodsarchivefailure--retryat"></span>`retryAt` | string | no | When the next `Job` starts. Absent for a failure that you have to fix first. Set the annotation `recording.liken.sh/retry-archive` after that. |

### status.chords

How it goes with the chords of the session. The condition `ChordsSaved` has the summary. Nothing here changes `phase`, `Capturing`, or `Archived`. Absent for a session without `spec.chords`, and until its `Job` ended.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuschords--file"></span>`file` | string | no | The file in the archive claim, such as `practice-room/2026-12-21-1915/chords.yaml`. Absent until the archive has it. |
| <span id="statuschords--model"></span>`model` | string | no | The name of the model that found the chords. |
| <span id="statuschords--job"></span>`job` | string | no | The UID of the last `Job` whose result is in this status. |
| <span id="statuschords--failure"></span>`failure` | [object](#statuschordsfailure) | no | The last failed `Job`. Absent after a `Job` succeeds. |

#### status.chords.failure

The last failed `Job`. Absent after a `Job` succeeds.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuschordsfailure--command"></span>`command` | string | yes | What the `Job` was doing. One of: `name-chords`. |
| <span id="statuschordsfailure--reason"></span>`reason` | string | yes | The reason of the failure, which is also the reason of the `ChordsSaved` condition. |
| <span id="statuschordsfailure--message"></span>`message` | string | yes | What went wrong. |
| <span id="statuschordsfailure--attempts"></span>`attempts` | integer | yes | How many `Job`s failed in a row. |
| <span id="statuschordsfailure--retryat"></span>`retryAt` | string | no | When the next `Job` starts. Absent for a failure that you have to fix first. Set the annotation `recording.liken.sh/retry-archive` after that. |

### status.conditions[]

`Capturing` is `True` while the interface's audio is being saved as it arrives. It is `False` when the session waits, when the audio stops, and when the `Source` is muted or not at 100%. It is `Unknown` when the operator can't reach the recorder. `Continuous` is `True` while the recording has no gaps up to its last sample, and `False` when the recorder lost audio that it had saved. `Archived` is `True` when the archive has every file and the current markers. `PlayAlongCaptured` is only about the song that you play along to: it is `True` while the song is being saved, and after the archive has it. `PodsCaptured` is the same for the notes of the `Sequencer`s. `ChordsSaved` is `True` when the archive has the chords of every input in `spec.chords`, and absent without that field. The guide [Troubleshoot a session](/docs/guides/troubleshoot/) explains the reasons.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The name of the condition. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition holds. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` that the condition is about. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One word for why the condition has this status. |
| <span id="statusconditions--message"></span>`message` | string | no | The explanation, with the names and values involved. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When `status` last changed. |
