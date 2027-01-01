---
title: Sequencer
weight: 27
toc: true
---

<!-- Generated from deploy/sequencers-crd.yaml by crdref. Do not edit. -->

# `Sequencer`

A program that plays an instrument on the beat of a `MidiClock`, such as the drums. The operator runs the program's image in a pod in the namespace of the `Sequencer`, on the machine of the clock and the instrument. What it plays is also a `MidiPort`, so a recorder can claim it and a second instrument can play it. When the program ends, the operator ends the notes on its channel and on no other. The guide [Run a sequencer](/docs/guides/run-a-sequencer/) shows how to declare one, and [Write a sequencer](/docs/guides/write-a-sequencer/) how to write one.

## spec

The program, the clock that it follows, and what it plays. A change of `image` or `files` replaces the pod, and a change of `clock`, `plays`, or `hears` replaces the pod and its claim. A change of `pattern`, `form`, or `muted` replaces nothing.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--image"></span>`image` | string | yes | The container image of the program. It runs with the entrypoint and the user of the image, without privileges and without a token for the API server. The program reads the clock from the MIDI device in `MIDI_DEVICE_CLOCK`, and plays on the one in `MIDI_DEVICE_OUT`, on the channel in `MIDI_CHANNEL_OUT`. |
| <span id="spec--clock"></span>`clock` | string | yes | The name of the `MidiClock` that the program follows. It has to be on the machine of the instrument. |
| <span id="spec--plays"></span>`plays` | [object](#specplays) | yes | The instrument and the channel. Name a `synthesizer`, or select a port with `selector`, but not both. |
| <span id="spec--hears"></span>`hears` | [\[\]object](#spechears) | no | What the program hears beside the clock, such as the keyboard that a bass follows, or another `Sequencer`. Each entry takes one more virtual cable. The keyboard still plays what it plays without the program. The program starts without a port that isn't there, and hears it as soon as it is. The condition `Hearing` says what is missing. |
| <span id="spec--files"></span>`files` | [object](#specfiles) | no | Files that the program plays, such as MIDI files for `midi-operator-file-player`. The program finds them in `/files` and can only read them. It lists the ones that it can play in `status.patterns`, also ones that you add while it runs. When you omit it, the program has the files of its image. The guide [Play a MIDI file](/docs/guides/play-a-midi-file/) shows both places. A program has to know about files, so leave it out for drums, a bass, or a click. |
| <span id="spec--pattern"></span>`pattern` | string | no | The name of a pattern from `status.patterns`. A change is heard from the next bar on. When you omit it and the image has forms, as the drums and the bass of this project do, the pattern with the lowest `program` plays, also when you take the name out while it runs. A program without forms starts with its own default, and keeps the pattern that it has when you take the name out. |
| <span id="spec--form"></span>`form` | string | no | The name of a form from `status.forms`. A form says what the program does with its pattern in larger circles, such as a fill every 8 bars. It works without a `pattern` too. When you omit it, the program plays the default of its pattern, which is in `status.form`. |
| <span id="spec--muted"></span>`muted` | boolean | no | `true` keeps the program's notes from every instrument and from every other `Sequencer` that hears it, from the next bar on, after 4 seconds without a new bar, or at once while the clock stands. The program plays on, so it's in the right place when you set it back to `false`. A pod that claimed the program's port, such as a recorder, still gets the notes. The default is `false`. Default: `false`. |

### spec.plays

The instrument and the channel. Name a `synthesizer`, or select a port with `selector`, but not both.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplays--synthesizer"></span>`synthesizer` | string | no | The name of a `Synthesizer`. The program plays its MIDI IN jack, and `Ready` says so when nothing in the instrument receives the channel. |
| <span id="specplays--selector"></span>`selector` | string | no | A CEL expression that must match exactly one `Destination`, for an instrument with no `Synthesizer`. It reads the same attributes as `spec.from.selector` of a `MidiConnection`, for example `device.attributes["midi.liken.sh"].vendor == "1397"`. |
| <span id="specplays--channel"></span>`channel` | integer | yes | The MIDI channel that the program plays on, from 1 to 16. Drums are usually on channel 10. When the program ends, the operator ends every note on this channel, also the ones of somebody else who plays on it. So give each program a channel of its own. |

### spec.hears[]

What the program hears beside the clock, such as the keyboard that a bass follows, or another `Sequencer`. Each entry takes one more virtual cable. The keyboard still plays what it plays without the program. The program starts without a port that isn't there, and hears it as soon as it is. The condition `Hearing` says what is missing.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spechears--name"></span>`name` | string | yes | What the notes are for, in lowercase letters. The program decides which names it knows. It reads the notes of `chords` from the MIDI device in `MIDI_DEVICE_CHORDS`. `clock` and `out` aren't allowed, because every program has those two. Pattern: `^[a-z]+$`. |
| <span id="spechears--selector"></span>`selector` | string | yes | A CEL expression that must match exactly one `Source` on the machine of the clock. It reads the same attributes as `spec.from.selector` of a `MidiConnection`. To hear another `Sequencer`, use its `sequencer` and `sequencerNamespace`. Two of them can hear each other. |
| <span id="spechears--channel"></span>`channel` | integer | no | The MIDI channel that the program listens to, from 1 to 16. The program gets every channel of the port and has to obey this one, which is in `MIDI_CHANNEL_CHORDS` for the entry `chords`. When you omit it, the program decides. |

### spec.files

Files that the program plays, such as MIDI files for `midi-operator-file-player`. The program finds them in `/files` and can only read them. It lists the ones that it can play in `status.patterns`, also ones that you add while it runs. When you omit it, the program has the files of its image. The guide [Play a MIDI file](/docs/guides/play-a-midi-file/) shows both places. A program has to know about files, so leave it out for drums, a bass, or a click.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfiles--configmap"></span>`configMap` | [object](#specfilesconfigmap) | no | A `ConfigMap` in the namespace of the `Sequencer`. Each key is the name of a file. It holds up to 1 MiB, which is enough for dozens of songs. |
| <span id="specfiles--persistentvolumeclaim"></span>`persistentVolumeClaim` | [object](#specfilespersistentvolumeclaim) | no | A claim in the namespace of the `Sequencer`, such as a share on a NAS or a git repository through [`git-csi-driver`](https://liken.sh/git/). The machine of the clock has to reach its volume. |

#### spec.files.configMap

A `ConfigMap` in the namespace of the `Sequencer`. Each key is the name of a file. It holds up to 1 MiB, which is enough for dozens of songs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfilesconfigmap--name"></span>`name` | string | yes | The name of the `ConfigMap`. It can come later than the `Sequencer`. |

#### spec.files.persistentVolumeClaim

A claim in the namespace of the `Sequencer`, such as a share on a NAS or a git repository through [`git-csi-driver`](https://liken.sh/git/). The machine of the clock has to reach its volume.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfilespersistentvolumeclaim--claimname"></span>`claimName` | string | yes | The name of the `PersistentVolumeClaim`. |

## status

Where the program runs, what it can play, and whether it's heard.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--node"></span>`node` | string | no | The `Node` of the machine that has the clock and the instrument. It's absent until both are found on one. |
| <span id="status--port"></span>`port` | string | no | The `MidiPort` that has what the program plays. It exists while the `Sequencer` has a machine, also while its pod restarts. |
| <span id="status--destination"></span>`destination` | string | no | The `MidiPort` of the instrument that the program plays. |
| <span id="status--hears"></span>`hears` | [\[\]object](#statushears) | no | The `MidiPort` that each entry of `spec.hears` chose. It stays the choice while it matches, also when somebody plugs in a second one that does. When it's gone, the entry keeps its name, and the program hears it again when it's back. An entry that never found a port isn't in the list. |
| <span id="status--restarts"></span>`restarts` | integer | no | How many times the program has ended in its current pod. The operator ends the notes on the channel each time. |
| <span id="status--pattern"></span>`pattern` | string | no | The name of the file that plays while `spec.pattern` is empty. That's the first one in `status.patterns` that is in the clock's meter. While the clock stands, that's the meter in its `spec.internal`, or the one of its last run when another program sends the clock. Only a `Sequencer` with `spec.files` has it, because each other program has a default of its own. |
| <span id="status--patterns"></span>`patterns` | [\[\]object](#statuspatterns) | no | What the program can play, from the file `/sequencer.yaml` of its image, or from `spec.files`. The list is empty when the image has no such file, and a list that is too long for the pod's status loses its last entries. A file over 64 KiB is refused. |
| <span id="status--form"></span>`form` | string | no | The name of the form that plays. That's `spec.form`, or else the default of the pattern, or else `plain`. It's also `plain` when the chosen form is in another meter than the clock. A program whose image has no forms has none. |
| <span id="status--forms"></span>`forms` | [\[\]object](#statusforms) | no | The forms that the program can play, from the file `/sequencer.yaml` of its image. The list is empty when the image has none, and then `spec.form` does nothing. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` is `True` with the reason `CablesConnected` when the program runs and is connected to the instrument. The clock can be stopped, and the program can be muted. When it's `False`, the reason says why, and the message has the details. `ClockNotFound` and `SynthesizerNotFound`: nothing has the name. `ClockNotReady`: the clock has no machine. `DifferentMachines`: the clock and the instrument aren't on one machine. A selector or a `Synthesizer` can also have the reasons of a `MidiConnection`: `InvalidSelector`, `NoMatch`, `SeveralMatches`, and `NodeNotReady`. `NoFreeCable`: the machine has fewer free virtual MIDI cables for programs than this one needs. `Starting`: the pod starts, or the pod of an earlier spec is ending. `ImagePullFailed`: the kubelet can't pull the image. `ContainerRestarting`: the program ended, and the kubelet starts it again. `PodRefused`: the API server, the scheduler, or the kubelet refused the pod. `NameTaken`: a `Pod` or a `ResourceClaim` of somebody else has the name of the `Sequencer`, and the operator doesn't touch it. `ConnectFailed`: the kernel refused the connection to the instrument. `ChannelNotReceived`: the `Synthesizer` reports that nothing in it receives the channel, as in Patch mode. `PatternsRefused`: the image's `/sequencer.yaml` can't be read, and the program plays its default. `PatternNotFound`: the image has no pattern with the name. `FormNotFound`: the image has no form with the name, and the program plays its default. `MeterNotPlayed`: the pattern or the form is in another meter than the clock. In place of such a form, the program plays `plain`. `NothingToPlay`: the program found no file in `spec.files` that it can play. When it can't play some of them, the message names those and says why, also while the others play. `Hearing` is about `spec.hears`, and a `Sequencer` without it has no such condition. It's `True` with the reason `PortsFound` when each entry has a port. When it's `False`, the program plays without what it doesn't hear, and the message names the entry. The reasons are those of a selector: `InvalidSelector`, `NoMatch`, `SeveralMatches`, `DifferentMachines`, and `NodeNotReady`. `ConnectFailed`: the kernel refused the connection from the port. It's `Unknown` with the reason of `Ready` while the clock has no machine, and when a port comes while the instrument is missing. The mute of another `Sequencer` changes nothing in it. |

### status.hears[]

The `MidiPort` that each entry of `spec.hears` chose. It stays the choice while it matches, also when somebody plugs in a second one that does. When it's gone, the entry keeps its name, and the program hears it again when it's back. An entry that never found a port isn't in the list.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statushears--name"></span>`name` | string | yes | The name of the entry. |
| <span id="statushears--port"></span>`port` | string | yes | The `MidiPort`, on the machine in `status.node`. |

### status.patterns[]

What the program can play, from the file `/sequencer.yaml` of its image, or from `spec.files`. The list is empty when the image has no such file, and a list that is too long for the pod's status loses its last entries. A file over 64 KiB is refused.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspatterns--name"></span>`name` | string | yes | The name to write in `spec.pattern`. |
| <span id="statuspatterns--style"></span>`style` | string | no | The style of music, such as `rock`. |
| <span id="statuspatterns--program"></span>`program` | integer | yes | The number that selects the pattern, from 1 to 128. The operator sends it to the program as a MIDI Program Change. |
| <span id="statuspatterns--beats"></span>`beats` | integer | no | The beats in a bar of the pattern. Without a meter, the pattern plays in every one. |
| <span id="statuspatterns--unit"></span>`unit` | integer | no | The note that is one beat, such as 4 for a quarter note. |
| <span id="statuspatterns--quarternotesperminute"></span>`quarterNotesPerMinute` | number | no | The tempo that the pattern was written for. The program plays at the clock's tempo. |
| <span id="statuspatterns--form"></span>`form` | string | no | The form that the pattern has by default. Without one, it's the form with the pattern's style in `defaultFor`. |

### status.forms[]

The forms that the program can play, from the file `/sequencer.yaml` of its image. The list is empty when the image has none, and then `spec.form` does nothing.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusforms--name"></span>`name` | string | yes | The name to write in `spec.form`. |
| <span id="statusforms--number"></span>`number` | integer | yes | The number that selects the form, from 1 to 127. The operator sends it to the program as the value of a MIDI Control Change 3. |
| <span id="statusforms--beats"></span>`beats` | integer | no | The beats in a bar of the form. Without a meter, the form goes with patterns in every one. |
| <span id="statusforms--unit"></span>`unit` | integer | no | The note that is one beat, such as 4 for a quarter note. |
| <span id="statusforms--defaultfor"></span>`defaultFor` | []string | no | The styles whose patterns play this form while `spec.form` is empty, such as `rock`. |

### status.conditions[]

`Ready` is `True` with the reason `CablesConnected` when the program runs and is connected to the instrument. The clock can be stopped, and the program can be muted. When it's `False`, the reason says why, and the message has the details. `ClockNotFound` and `SynthesizerNotFound`: nothing has the name. `ClockNotReady`: the clock has no machine. `DifferentMachines`: the clock and the instrument aren't on one machine. A selector or a `Synthesizer` can also have the reasons of a `MidiConnection`: `InvalidSelector`, `NoMatch`, `SeveralMatches`, and `NodeNotReady`. `NoFreeCable`: the machine has fewer free virtual MIDI cables for programs than this one needs. `Starting`: the pod starts, or the pod of an earlier spec is ending. `ImagePullFailed`: the kubelet can't pull the image. `ContainerRestarting`: the program ended, and the kubelet starts it again. `PodRefused`: the API server, the scheduler, or the kubelet refused the pod. `NameTaken`: a `Pod` or a `ResourceClaim` of somebody else has the name of the `Sequencer`, and the operator doesn't touch it. `ConnectFailed`: the kernel refused the connection to the instrument. `ChannelNotReceived`: the `Synthesizer` reports that nothing in it receives the channel, as in Patch mode. `PatternsRefused`: the image's `/sequencer.yaml` can't be read, and the program plays its default. `PatternNotFound`: the image has no pattern with the name. `FormNotFound`: the image has no form with the name, and the program plays its default. `MeterNotPlayed`: the pattern or the form is in another meter than the clock. In place of such a form, the program plays `plain`. `NothingToPlay`: the program found no file in `spec.files` that it can play. When it can't play some of them, the message names those and says why, also while the others play. `Hearing` is about `spec.hears`, and a `Sequencer` without it has no such condition. It's `True` with the reason `PortsFound` when each entry has a port. When it's `False`, the program plays without what it doesn't hear, and the message names the entry. The reasons are those of a selector: `InvalidSelector`, `NoMatch`, `SeveralMatches`, `DifferentMachines`, and `NodeNotReady`. `ConnectFailed`: the kernel refused the connection from the port. It's `Unknown` with the reason of `Ready` while the clock has no machine, and when a port comes while the instrument is missing. The mute of another `Sequencer` changes nothing in it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Connected. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
