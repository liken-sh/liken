---
title: Song
weight: 30
toc: true
---

<!-- Generated from deploy/songs-crd.yaml by crdref. Do not edit. -->

# `Song`

Music that somebody records in layers. Each layer is one musical line, and each take of it is a stretch of a [`Recording`](/docs/reference/recordings/). A `Song` has no sound of its own. If you delete it, every file stays. The keys on the screen of a `Recorder` create it and change it.

## spec

The layers, their takes, and the click. The keys on the screen write it, and you can edit it with `kubectl`, for example to name a layer. Leave a `Song` out of a repository that Flux applies, because each apply takes back what somebody did with the keys. Places in the song are frames at `sampleRate`, and frame 0 is its start.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--recorder"></span>`recorder` | string | yes | The name of the [`Recorder`](/docs/reference/recorders/) in the same namespace that plays the song and records its takes. It needs `spec.layers`. You can't change this field. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spec--samplerate"></span>`sampleRate` | integer | yes | How many frames of the song are one second. The player converts a `Recording` with another rate. You can't change this field. |
| <span id="spec--title"></span>`title` | string | no | What the screen calls the song, beside its date. If you leave it out, the screen shows only the date. |
| <span id="spec--click"></span>`click` | [object](#specclick) | no | The metronome, which is in no file. If you leave it out, the song has no tempo, and 4 seconds without a click come before each take. |
| <span id="spec--grid"></span>`grid` | [object](#specgrid) | no | The tempo that the layers were played to, with beat 1 at the start. The first layer decides it. Absent when that one had no click and no count-in. The song then has no bars. It doesn't count while every layer is deleted, and the next one replaces it. |
| <span id="spec--sections"></span>`sections` | [\[\]object](#specsections) | no | The parts of the song, such as a verse or the chorus. The arrows go to their places. |
| <span id="spec--flags"></span>`flags` | [\[\]object](#specflags) | no | The old name of `sections`, which counts only while the song has no `sections`. The first key that changes a section moves them there. The next version of this kind won't have it. |
| <span id="spec--layers"></span>`layers` | [\[\]object](#speclayers) | no | The musical lines, in the order of the rows on the screen. |
| <span id="spec--takes"></span>`takes` | [\[\]object](#spectakes) | no | Every attempt at a layer, also the ones that don't play. If you remove one, its sound stays in the files, but the screen can't find it any more. |

### spec.click

The metronome, which is in no file. If you leave it out, the song has no tempo, and 4 seconds without a click come before each take.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclick--beatsperminute"></span>`beatsPerMinute` | number | yes | How many clicks a minute has, from 40 to 480. In 6/8, a click is an eighth. Another tempo moves only the click, and the layers play as they are. |
| <span id="specclick--beats"></span>`beats` | integer | no | How many clicks a bar has: 2, 3, 4, or 6. One of: `2`, `3`, `4`, `6`. Default: `4`. |
| <span id="specclick--unit"></span>`unit` | integer | no | The note that a click stands for: 4, or 8 with 6 beats. One of: `4`, `8`. Default: `4`. |
| <span id="specclick--muted"></span>`muted` | boolean | no | Whether nobody hears the click. A count-in is heard all the same. Default: `false`. |
| <span id="specclick--countinbars"></span>`countInBars` | integer | no | How many bars the click counts before a take, from 0 to 2. Default: `1`. |

### spec.grid

The tempo that the layers were played to, with beat 1 at the start. The first layer decides it. Absent when that one had no click and no count-in. The song then has no bars. It doesn't count while every layer is deleted, and the next one replaces it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specgrid--beatsperminute"></span>`beatsPerMinute` | number | yes | How many clicks a minute had. |

### spec.sections[]

The parts of the song, such as a verse or the chorus. The arrows go to their places.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsections--letter"></span>`letter` | string | yes | What identifies the section: `A` to `Z`, and then `AA` and so on. The keys give each new section the letter after the last one. Pattern: `^[A-Z]{1,2}$`. |
| <span id="specsections--name"></span>`name` | string | no | What the screen calls the place, such as `chorus`. If you leave it out, the screen shows the letter. |
| <span id="specsections--at"></span>`at` | integer | yes | The frame of the song. |

### spec.flags[]

The old name of `sections`, which counts only while the song has no `sections`. The first key that changes a section moves them there. The next version of this kind won't have it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specflags--letter"></span>`letter` | string | yes | As in `sections`. Pattern: `^[A-Z]{1,2}$`. |
| <span id="specflags--name"></span>`name` | string | no | As in `sections`. |
| <span id="specflags--at"></span>`at` | integer | yes | As in `sections`. |

### spec.layers[]

The musical lines, in the order of the rows on the screen.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speclayers--id"></span>`id` | string | yes | What the takes call the layer, such as `l1`. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="speclayers--name"></span>`name` | string | yes | What the screen calls the layer. A new one has the name of its input, such as `guitar 2`. |
| <span id="speclayers--take"></span>`take` | string | no | The `id` of the take that plays. If you leave it out, the layer is silent. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="speclayers--muted"></span>`muted` | boolean | no | Whether nobody hears the layer. While a layer is in solo, this has no effect. Default: `false`. |
| <span id="speclayers--soloed"></span>`soloed` | boolean | no | Whether the layer is in solo. While one or more are, only those are heard, also the muted ones among them. The click goes on. Default: `false`. |
| <span id="speclayers--deleted"></span>`deleted` | boolean | no | Whether somebody deleted the layer. It then has no sound and no row on the screen, its solo doesn't count, and the song can be shorter. `false` brings back the same layer with its takes. `control` writes this when somebody presses `delete`. |

### spec.takes[]

Every attempt at a layer, also the ones that don't play. If you remove one, its sound stays in the files, but the screen can't find it any more.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectakes--id"></span>`id` | string | yes | What the other fields call the take, such as `t1`. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="spectakes--number"></span>`number` | integer | yes | The number on the screen. The takes of a layer count from 1, and no number is given twice. |
| <span id="spectakes--layer"></span>`layer` | string | yes | The `id` of the layer. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="spectakes--inputs"></span>`inputs` | []string | yes | The tracks of the `Recording` that the take plays, by the names in its `status.snapshot.tracks`. Several are one sound, such as the two sides of a pair or the microphones of a drum kit. Change it when the screen chose the wrong input. |
| <span id="spectakes--recording"></span>`recording` | [object](#spectakesrecording) | yes | The `Recording` whose files have the sound. It can't change. |
| <span id="spectakes--from"></span>`from` | integer | yes | The first frame of the take in the files, at the rate of the `Recording`. |
| <span id="spectakes--frames"></span>`frames` | integer | no | How long the take is, in frames of the files. Absent while somebody plays it. A take that never got an end stops at the next take of its `Recording`, or with the `Recording`. |
| <span id="spectakes--at"></span>`at` | integer | yes | The frame of the song at which the take begins. It is negative when somebody began in the count-in. |
| <span id="spectakes--breaks"></span>`breaks` | [\[\]object](#spectakesbreaks) | no | The places at which the session lost sound, in their order. The files don't have that time, so the rest of the take is later in the song, and the layer is silent for the time that is missing. `control` writes this for a session with a clock, from its `status.tempo`. It is still one take for every key. |
| <span id="spectakes--over"></span>`over` | string | no | The `id` of another take that this one replaces a stretch of. The layer plays the other take before and after this one. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="spectakes--thrownaway"></span>`thrownAway` | boolean | no | Whether the take is hidden. Its sound stays, and the screen can bring it back. |

#### spec.takes[].recording

The `Recording` whose files have the sound. It can't change.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectakesrecording--name"></span>`name` | string | yes | The name of the `Recording`. |
| <span id="spectakesrecording--uid"></span>`uid` | string | yes | The `metadata.uid` of the `Recording`, which its files have in the outbox. Pattern: `^[A-Za-z0-9]([-A-Za-z0-9]*[A-Za-z0-9])?$`. |

#### spec.takes[].breaks[]

The places at which the session lost sound, in their order. The files don't have that time, so the rest of the take is later in the song, and the layer is silent for the time that is missing. `control` writes this for a session with a clock, from its `status.tempo`. It is still one take for every key.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectakesbreaks--from"></span>`from` | integer | yes | The first frame of the files after the break, at the rate of the `Recording`. A break that isn't after the one before it, both here and in `at`, doesn't count. |
| <span id="spectakesbreaks--at"></span>`at` | integer | yes | The frame of the song at which that frame plays. |

## status

What `recording-operator` found out about the takes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--chords"></span>`chords` | [\[\]object](#statuschords) | no | The chords of the takes. Right after a take of an input in [`spec.chords.inputs`](/docs/reference/recorders/) of the `Recorder`, the chord finder hears all of it again and `control` writes what it found, once for each take. The screen shows the chords of one layer over the whole song: of the first one in `spec.layers` that isn't deleted, that has a take with chords, and whose take has such an input. It doesn't matter whether that layer is muted. Take an input out of `spec.chords.inputs` to see the chords of the next layer. |
| <span id="status--recordings"></span>`recordings` | [\[\]object](#statusrecordings) | no | The `Recording`s that the takes name, with the place of their files. The operator writes this. An entry stays when somebody deletes the `Recording`, because the files can outlast it. |

### status.chords[]

The chords of the takes. Right after a take of an input in [`spec.chords.inputs`](/docs/reference/recorders/) of the `Recorder`, the chord finder hears all of it again and `control` writes what it found, once for each take. The screen shows the chords of one layer over the whole song: of the first one in `spec.layers` that isn't deleted, that has a take with chords, and whose take has such an input. It doesn't matter whether that layer is muted. Take an input out of `spec.chords.inputs` to see the chords of the next layer.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuschords--take"></span>`take` | string | yes | The `id` of the take. |
| <span id="statuschords--inputs"></span>`inputs` | []string | yes | The inputs that the chord finder heard, as one sound. The chords don't count any more when somebody gave the take another input and one of these is gone from it. |
| <span id="statuschords--chords"></span>`chords` | [\[\]object](#statuschordschords) | no | The chords in their order. Between two of them, nothing sounds. Absent when no chord sounds in the take. |

#### status.chords[].chords[]

The chords in their order. Between two of them, nothing sounds. Absent when no chord sounds in the take.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuschordschords--name"></span>`name` | string | no | The chord, such as `Am`. A name with a 5, such as `A5`, is a chord whose third wasn't clear. Absent where something sounds and the chord finder isn't sure of its name. |
| <span id="statuschordschords--from"></span>`from` | integer | yes | The frame of the files at which the chord begins, as `from` of the take counts them. |
| <span id="statuschordschords--frames"></span>`frames` | integer | yes | How long it is, in frames of the files. |

### status.recordings[]

The `Recording`s that the takes name, with the place of their files. The operator writes this. An entry stays when somebody deletes the `Recording`, because the files can outlast it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusrecordings--name"></span>`name` | string | yes | The name of the `Recording`. |
| <span id="statusrecordings--uid"></span>`uid` | string | yes | The `metadata.uid` of the `Recording`. |
| <span id="statusrecordings--startedat"></span>`startedAt` | string | no | When the `Recording` began. The earliest one is the date of the song on the screen. Absent until the recorder has audio. |
| <span id="statusrecordings--samplerate"></span>`sampleRate` | integer | no | The rate of its files, in Hz. Absent until the recorder has audio. |
| <span id="statusrecordings--frames"></span>`frames` | integer | no | How long each of its files is. Absent until the session is over. |
| <span id="statusrecordings--archive"></span>`archive` | [object](#statusrecordingsarchive) | no | Where the archive has the files. Absent while they are only in the outbox. |

#### status.recordings[].archive

Where the archive has the files. Absent while they are only in the outbox.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusrecordingsarchive--claimname"></span>`claimName` | string | yes | The name of the `PersistentVolumeClaim`. |
| <span id="statusrecordingsarchive--directory"></span>`directory` | string | yes | The directory of the session on that volume. |
