---
title: Recorder
weight: 20
toc: true
---

<!-- Generated from deploy/recorders-crd.yaml by crdref. Do not edit. -->

# `Recorder`

The settings that every session of a studio repeats, with a screen that shows what the studio is doing and a key that starts and stops a session. A press of the space bar creates a [`Recording`](/docs/reference/recordings/) with these settings, and the next press ends it. The `Recording`s stay when you delete the `Recorder`. The guide [Start and stop with a keyboard](/docs/guides/start-and-stop-with-a-keyboard/) sets one up.

## spec

What the next session records, and the screen. A new `Recording` copies every field but `screen`, `live`, `tuner`, `playAlong`, `chords`, `layers`, `pads`, and `clock`, so an edit doesn't change a session that has started.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--studio"></span>`studio` | string | yes | The name of a [`Studio`](https://liken.sh/studio/docs/reference/studios/) in the same namespace. The screen shows any session of this `Studio`, and the key ends it, also when somebody else created the `Recording`. You can't change this field. For another `Studio`, create another `Recorder`. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spec--channels"></span>`channels` | [object](#specchannels) | no | The channels to record. If you leave it out, a session records every channel that the `Studio` names. All of the channels must be on one audio interface. |
| <span id="spec--outbox"></span>`outbox` | [object](#specoutbox) | yes | Where the recorder writes during a session. The [`outbox` of a `Recording`](/docs/reference/recordings/#spec--outbox) says which kind of disk to use. |
| <span id="spec--archive"></span>`archive` | [object](#specarchive) | yes | Where the finished files go. It can be the same claim as `outbox`. |
| <span id="spec--timezone"></span>`timeZone` | string | no | The IANA name of the time zone for the date and time in the names of the `Recording`s and in the archive, such as `America/New_York`. If you leave it out, the operator uses UTC. |
| <span id="spec--maxduration"></span>`maxDuration` | string | no | How long a session can last if nobody presses the key again, such as `12h` or `1h30m`. It counts from the first sample. Choose more time than your longest session needs. `0s` means no limit. Default: `12h`. Pattern: `^([0-9]{1,5}h)?([0-9]{1,5}m)?([0-9]{1,5}s)?$`. |
| <span id="spec--screen"></span>`screen` | [object](#specscreen) | no | The screen that shows the state of the studio, and the keyboard whose space bar starts and stops a session. The operator runs one pod for both. If you leave it out, no pod runs. |
| <span id="spec--live"></span>`live` | [object](#speclive) | no | What the screen shows of the music while no session runs. If you leave it out, the screen shows nothing of it. `live` captures no sound, and nothing of what it shows is saved. Without [`tuner`](#spec--tuner), nothing listens to the sound between sessions. It has no effect without `screen`. An edit applies to the running screen at once. See [Show what somebody plays](/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays). |
| <span id="spec--tuner"></span>`tuner` | [object](#spectuner) | no | With this field, the operator runs one more pod, the tuner, which listens to its `inputs` all the time, also when nobody records and the screen is dark. It saves none of the sound, and only the pitch leaves its memory. The screen shows the note of the loudest player, how many cents it is off, and how it moved through the last seconds, on Ready and during a session. `tuner: {}` is enough to turn it on when the `Studio` has a `playback`. If you leave it out, no pod of the `Recorder` has access to the microphones between sessions, unless it has `chords` or `playAlong`. The tuner runs on the machine with the audio interface, and has a claim for the `Sink` of `playback`, through which it reaches the sound. While the interface is off, the pod waits for it. `tuner` has no effect without `screen`. The pod gives its place on a full machine to a session. See [Show the pitch](/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch). |
| <span id="spec--playalong"></span>`playAlong` | [object](#specplayalong) | no | Takes parts such as the vocals or the guitar out of a song while it plays, so that somebody in the room can play them. The operator runs one more pod, the splitter, which reads the song all the time, splits it, and sends it back to the mixer some seconds later without the parts in `without`. It does so while the mixer mutes the channels of the backing track. While the mixer doesn't, people hear the phone itself, and the splitter rests. The screen shows the parts, a key for each, and the key `S`, which changes that mute. It is on when `backingTrack` and `model.image` are set. It has no effect without `screen`. See [Play along to a song](/docs/guides/play-along/). |
| <span id="spec--chords"></span>`chords` | [object](#specchords) | no | The chord finder, one more pod that listens to `inputs` and finds which chord sounds now, and which one is next when it can know that. Without `inputs`, there is none. It saves none of the sound. It runs on the machine with the audio interface, and has a claim for the `Sink` of `playback`, through which it reaches the sound. While the interface is off, the pod waits for it. The pod gives its place on a full machine to a session. The chord finder has no effect without `screen`. See [Show the chords](/docs/guides/show-the-chords/). With `layers`, it also hears each take of `inputs` once more when it is over, for the chords of the whole song in `status.chords` of the [`Song`](/docs/reference/songs/). For that, its pod mounts the outbox, read-only. A session that a key starts copies `inputs` and `model` into its `Recording`, and saves the chords of the same `inputs` beside its tracks. An edit here changes only the sessions after it. See [The chords of a session](/docs/guides/record-a-session/#the-chords-of-a-session). |
| <span id="spec--layers"></span>`layers` | [object](#speclayers) | no | Lets somebody record a [`Song`](/docs/reference/songs/) in layers with the keys on the screen: a guitar, then a voice over it. The operator runs one more pod, the player, which plays the earlier layers and a click into the mixer. It has no effect without `screen`. If you leave it out, the screen has no songs. |
| <span id="spec--pads"></span>`pads` | [object](#specpads) | no | Lets the pads of a MIDI keyboard do what keys of the computer keyboard do, so that somebody with an instrument in their hands can hit "record". The operator runs the listener for it, which reads the keyboard all the time and takes one virtual cable, or none more when `live.notes` runs it already. The screen doesn't show the notes of these pads. It has no effect without `screen`. An edit applies to the running screen at once. See [Hit a pad in place of a key](/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key). |
| <span id="spec--clock"></span>`clock` | [object](#specclock) | no | Lets somebody start a [`MidiClock`](https://liken.sh/midi/docs/reference/midiclocks/) that has the speed of the mixer, so that drum machines and sequencers play in time with what the studio records. The operator runs one more pod, the conductor, which sends the clock. It needs `name` and `playback`, and no `screen`. The guide [Play with a MIDI clock](/docs/guides/play-with-a-midi-clock/) has an example. If you leave it out, there is no such pod. |

### spec.channels

The channels to record. If you leave it out, a session records every channel that the `Studio` names. All of the channels must be on one audio interface.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchannels--include"></span>`include` | []string | no | Names of channels and groups of the `Studio`. A group selects all of its channels. If you leave it out, it selects every channel. |
| <span id="specchannels--exclude"></span>`exclude` | []string | no | Names of channels and groups to leave out. It applies after `include`. |

### spec.outbox

Where the recorder writes during a session. The [`outbox` of a `Recording`](/docs/reference/recordings/#spec--outbox) says which kind of disk to use.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specoutbox--claimname"></span>`claimName` | string | yes | The name of a `PersistentVolumeClaim` in the same namespace. |

### spec.archive

Where the finished files go. It can be the same claim as `outbox`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specarchive--claimname"></span>`claimName` | string | yes | The name of a `PersistentVolumeClaim` in the same namespace. It must accept writes from user and group 1000. |

### spec.screen

The screen that shows the state of the studio, and the keyboard whose space bar starts and stops a session. The operator runs one pod for both. If you leave it out, no pod runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specscreen--resourceclaimtemplatename"></span>`resourceClaimTemplateName` | string | yes | The name of a `ResourceClaimTemplate` in the same namespace, with three requests: `display` for the monitor, `render` for the GPU, and `keyboard`. All three have to be on one machine. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specscreen--darkafter"></span>`darkAfter` | string | no | How long the screen shows Ready before it goes black, such as `10m` or `1h30m`. `0s` means never. The screen stays lit while a session is active, while one is being saved or needs help, and while there is a message. It lights up when one of these begins, when somebody presses the space bar, and, with `live` or `tuner`, when somebody plays. An edit applies to the running screen at once. See [When the screen goes dark](/docs/guides/start-and-stop-with-a-keyboard/#when-the-screen-goes-dark). Default: `10m`. Pattern: `^([0-9]{1,5}h)?([0-9]{1,5}m)?([0-9]{1,5}s)?$`. |

### spec.live

What the screen shows of the music while no session runs. If you leave it out, the screen shows nothing of it. `live` captures no sound, and nothing of what it shows is saved. Without [`tuner`](#spec--tuner), nothing listens to the sound between sessions. It has no effect without `screen`. An edit applies to the running screen at once. See [Show what somebody plays](/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speclive--levels"></span>`levels` | boolean | no | Shows the level of each channel. The numbers come from the mixer over the network, about 20 times a second, and aren't sound. It needs a `Studio` whose interface is a `Mixer`. Default: `false`. |
| <span id="speclive--notes"></span>`notes` | boolean | no | Shows the notes, the pedals, and the sounds of each instrument in the `Studio`, also during a session. For that, the operator runs one more pod, the listener, which reads the MIDI ports in `playedFrom` all the time and takes one more virtual cable of each. With `clock`, it also shows the notes of each `Sequencer` that follows the clock. A second listener reads them while the conductor runs, and takes one more virtual cable of each `Sequencer`, but no more during a session. Default: `false`. |

### spec.tuner

With this field, the operator runs one more pod, the tuner, which listens to its `inputs` all the time, also when nobody records and the screen is dark. It saves none of the sound, and only the pitch leaves its memory. The screen shows the note of the loudest player, how many cents it is off, and how it moved through the last seconds, on Ready and during a session. `tuner: {}` is enough to turn it on when the `Studio` has a `playback`. If you leave it out, no pod of the `Recorder` has access to the microphones between sessions, unless it has `chords` or `playAlong`. The tuner runs on the machine with the audio interface, and has a claim for the `Sink` of `playback`, through which it reaches the sound. While the interface is off, the pod waits for it. `tuner` has no effect without `screen`. The pod gives its place on a full machine to a session. See [Show the pitch](/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectuner--inputs"></span>`inputs` | []string | no | What the tuner listens to, by the names of the `Studio`: a channel, a group, an instrument, or a backing track. A group is each of its channels, an instrument is its `returns`, and a name that is several of these is the first of them in this order. If you leave it out, the tuner listens to every channel that the `Recorder` records, whatever is on it: also a drum, a synthesizer, and a phone. All inputs are channels that the `Recorder` records, because the screen has a row for no other. At any time, the tuner looks at the three loudest of these channels only. A note that one of them holds for half a second lights a dark screen, also a note in a song from a phone. With a name that isn't in the `Studio` or isn't recorded, the tuner listens to the others, and the condition `TunerReady` is `False` and names it. |
| <span id="spectuner--playback"></span>`playback` | string | no | The name of one of the [`playback`](https://liken.sh/studio/docs/reference/studios/#spec--playback) entries of the `Studio`, on the machine with the audio interface that the tuner listens to. If you leave it out, it is the first entry. The tuner plays nothing there. It claims the entry's `Sink`, because a pod can hear an interface only with a claim for a part of it, and shares the claim with the splitter, the player, the conductor, and the chord finder of the same `Recorder`. No pod of anybody else can have the `Sink` meanwhile, also not the tuner of another `Recorder`. Without any `playback` in the `Studio`, no tuner runs, and `TunerReady` says what to add. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="spectuner--referencehertz"></span>`referenceHertz` | integer | no | The pitch of A4 in hertz, which every other note follows. An edit applies to the running screen at once. Default: `440`. |

### spec.playAlong

Takes parts such as the vocals or the guitar out of a song while it plays, so that somebody in the room can play them. The operator runs one more pod, the splitter, which reads the song all the time, splits it, and sends it back to the mixer some seconds later without the parts in `without`. It does so while the mixer mutes the channels of the backing track. While the mixer doesn't, people hear the phone itself, and the splitter rests. The screen shows the parts, a key for each, and the key `S`, which changes that mute. It is on when `backingTrack` and `model.image` are set. It has no effect without `screen`. See [Play along to a song](/docs/guides/play-along/).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayalong--backingtrack"></span>`backingTrack` | string | no | The name of one of the [`backingTracks`](https://liken.sh/studio/docs/reference/studios/) of the `Studio`. It needs a `playback`, on which the song comes back. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specplayalong--model"></span>`model` | [object](#specplayalongmodel) | no | What splits the song. |
| <span id="specplayalong--without"></span>`without` | []string | no | The names of the parts that nobody hears, such as `[vocals, guitar]`. `status.playAlong.parts` has the names that the model knows. If you leave it out, the whole song plays. The keys on the screen change this field, and so can `kubectl`. An edit applies at once. Leave it out of a manifest that Flux or `kubectl apply` owns. Otherwise each apply takes back what somebody chose with the keys. |

#### spec.playAlong.model

What splits the song.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayalongmodel--image"></span>`image` | string | no | An image that has only files: `model.json` and the weights of the model, such as `ghcr.io/liken-sh/htdemucs-6s`. The pod mounts it as a volume. An edit restarts the splitter. |

### spec.chords

The chord finder, one more pod that listens to `inputs` and finds which chord sounds now, and which one is next when it can know that. Without `inputs`, there is none. It saves none of the sound. It runs on the machine with the audio interface, and has a claim for the `Sink` of `playback`, through which it reaches the sound. While the interface is off, the pod waits for it. The pod gives its place on a full machine to a session. The chord finder has no effect without `screen`. See [Show the chords](/docs/guides/show-the-chords/). With `layers`, it also hears each take of `inputs` once more when it is over, for the chords of the whole song in `status.chords` of the [`Song`](/docs/reference/songs/). For that, its pod mounts the outbox, read-only. A session that a key starts copies `inputs` and `model` into its `Recording`, and saves the chords of the same `inputs` beside its tracks. An edit here changes only the sessions after it. See [The chords of a session](/docs/guides/record-a-session/#the-chords-of-a-session).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchords--inputs"></span>`inputs` | []string | no | Whose chords the screen shows, by the names of the `Studio`: a channel, a group, an instrument, or a backing track. A name that is several of these is the first of them in this order. The channels of one name, such as the `returns` of an instrument, are one sound, and all inputs are on one audio interface. The order matters: when several inputs have a chord, the line of chords on the live view has the one of the first, and `L` learns a chord loop from the first in each half of a bar. Without `inputs`, somebody can only type a loop. An input that `tuner` listens to too has its chord in the place of its note. The chords of an instrument come from its notes and not from its sound while a port of its `playedFrom` is there and the `Recorder` has `live.notes` or `pads`. The notes of MIDI channel 10, the drums of General MIDI, count for none. The backing track of `playAlong` is heard some seconds later than it arrives, so the chord finder knows its next chord for sure. With a name that isn't in the `Studio`, the chord finder listens to the others, and the condition `ChordsReady` is `False` and names it. An open microphone in a room with a band has chords of the whole band, so leave it out. |
| <span id="specchords--playback"></span>`playback` | string | no | The name of one of the [`playback`](https://liken.sh/studio/docs/reference/studios/#spec--playback) entries of the `Studio`, on the machine with the audio interface that the chord finder listens to. If you leave it out, it is the first entry. The chord finder plays nothing there. It claims the entry's `Sink` for the same reason as `tuner.playback`, and shares the claim with the other pods of the same `Recorder` that have the same `playback`. No pod of anybody else can have the `Sink` meanwhile. Without any `playback` in the `Studio`, no chord finder runs, and `ChordsReady` says what to add. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specchords--model"></span>`model` | [object](#specchordsmodel) | no | Another model of how chords sound, a small neural net, for the chord finder. If you leave it out, the chord finder uses its own. See [Give the chord finder another model](/docs/guides/show-the-chords/#give-the-chord-finder-another-model). |

#### spec.chords.model

Another model of how chords sound, a small neural net, for the chord finder. If you leave it out, the chord finder uses its own. See [Give the chord finder another model](/docs/guides/show-the-chords/#give-the-chord-finder-another-model).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specchordsmodel--image"></span>`image` | string | no | An image that has only files: `model.json` and the weights of the net, such as `registry.example.com/chords:1`. The pod mounts it as a volume. An edit restarts the chord finder, and the message of the condition `ChordsReady` names the model. With files that it can't use, the chord finder takes its own net, and the message says why. |

### spec.layers

Lets somebody record a [`Song`](/docs/reference/songs/) in layers with the keys on the screen: a guitar, then a voice over it. The operator runs one more pod, the player, which plays the earlier layers and a click into the mixer. It has no effect without `screen`. If you leave it out, the screen has no songs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speclayers--playback"></span>`playback` | string | yes | The name of one of the [`playback`](https://liken.sh/studio/docs/reference/studios/#spec--playback) entries of the `Studio`, on which the player plays. It can be the one of the backing track in `playAlong`. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="speclayers--roundtrip"></span>`roundTrip` | string | no | How long a sound takes from the player through the mixer and back into a file, beyond the delay that PipeWire knows, in milliseconds, such as `6.08ms`. `recorder measure` finds it. If you leave it out, a layer can be some milliseconds late, and the screen says so. Pattern: `^[0-9]{1,3}(\.[0-9]{1,3})?ms$`. |

### spec.pads

Lets the pads of a MIDI keyboard do what keys of the computer keyboard do, so that somebody with an instrument in their hands can hit "record". The operator runs the listener for it, which reads the keyboard all the time and takes one virtual cable, or none more when `live.notes` runs it already. The screen doesn't show the notes of these pads. It has no effect without `screen`. An edit applies to the running screen at once. See [Hit a pad in place of a key](/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specpads--port"></span>`port` | string | yes | The name of the MIDI port that has the pads: a `name` in the [`playedFrom`](https://liken.sh/studio/docs/reference/studios/#specinstruments--playedfrom) of an instrument of the `Studio`. |
| <span id="specpads--channel"></span>`channel` | integer | yes | The MIDI channel on which the pads send. It is 10 on most keyboards. A synthesizer often plays drums on channel 10, and then a pad is also a drum, so give the pads a channel that no part plays. With the channel of the piano keys, a low key does what a pad does. |
| <span id="specpads--keys"></span>`keys` | [\[\]object](#specpadskeys) | no | Which pad does what which key does. A list replaces the default as a whole. The default is for 8 pads in two rows that send the notes 36 to 43 from the lower left one: 40 is `space`, 41 `enter`, 42 `backspace`, 43 `j`, 36 `esc`, 37 `\`, 38 `b`, and 39 `]`. Their labels are `1` to `8` in the order of the notes, so `space` is pad 5. Several pads can have one key. |
| <span id="specpads--rows"></span>`rows` | [][]integer | no | How the pads lie, so that the page can draw them: the rows from the top, each a list of MIDI notes from the left. The default is `[[40, 41, 42, 43], [36, 37, 38, 39]]` when every note of `keys` is in it. When one isn't, there is no default and no picture, and the foot of the page names the pads by their labels. A note that isn't in `keys` is a pad that does nothing. The foot has room for 2 rows of 4 pads. A larger picture is only in the list of all keys, and the foot then names the pads too. Without a pad from `keys` in any row, there is no picture. |

#### spec.pads.keys[]

Which pad does what which key does. A list replaces the default as a whole. The default is for 8 pads in two rows that send the notes 36 to 43 from the lower left one: 40 is `space`, 41 `enter`, 42 `backspace`, 43 `j`, 36 `esc`, 37 `\`, 38 `b`, and 39 `]`. Their labels are `1` to `8` in the order of the notes, so `space` is pad 5. Several pads can have one key.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specpadskeys--note"></span>`note` | integer | yes | The number of the MIDI note that the pad sends. It is often another one than the number that is printed on the pad. |
| <span id="specpadskeys--key"></span>`key` | string | yes | The key, by its name on a US keyboard. What it does depends on the page that is open, and `/` shows the list. `j`, `[`, `]`, and `\` need `spec.clock`. In YAML, put `n` and the signs in quotes, and `\` in single ones. One of: `space`, `enter`, `backspace`, `delete`, `esc`, `home`, `up`, `down`, `left`, `right`, `-`, `=`, `/`, `[`, `]`, `\`, `b`, `c`, `f`, `g`, `i`, `j`, `l`, `k`, `m`, `n`, `r`, `s`, `t`, `x`. |
| <span id="specpadskeys--label"></span>`label` | string | no | What is printed on the pad, such as `"5"`, in quotes. It is often another number than the one of the note. The list of keys on the page has it in the picture of the pads. For a pad that isn't in `rows`, the page says `pad 5`, or `note 40` if you leave it out. |

### spec.clock

Lets somebody start a [`MidiClock`](https://liken.sh/midi/docs/reference/midiclocks/) that has the speed of the mixer, so that drum machines and sequencers play in time with what the studio records. The operator runs one more pod, the conductor, which sends the clock. It needs `name` and `playback`, and no `screen`. The guide [Play with a MIDI clock](/docs/guides/play-with-a-midi-clock/) has an example. If you leave it out, there is no such pod.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclock--name"></span>`name` | string | no | The name of the `MidiClock`. Only one program at a time can send it. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specclock--playback"></span>`playback` | string | no | The name of one of the [`playback`](https://liken.sh/studio/docs/reference/studios/#spec--playback) entries of the `Studio`. The clock has the speed of its audio interface. The conductor makes no sound on it. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specclock--beatsperminute"></span>`beatsPerMinute` | number | no | The tempo, in beats of the meter, so it counts eighths in 6/8. While the clock runs, a new tempo counts from the next beat. The default is 100. |
| <span id="specclock--beats"></span>`beats` | integer | no | How many beats a bar has, the upper number of the meter. While the clock runs, a new meter counts from the next bar. The default is 4. |
| <span id="specclock--unit"></span>`unit` | integer | no | The note that is one beat, the lower number of the meter. The default is 4, a quarter note. One of: `2`, `4`, `8`, `16`. |
| <span id="specclock--loop"></span>`loop` | [object](#specclockloop) | no | Chords that go around while the clock runs. The clock says them to every [`Sequencer`](https://liken.sh/midi/docs/reference/sequencers/), with the bar of the loop, a beat before each bar. The bass plays them, and the patterns of the drums and the bass begin with the loop. If you leave it out, the clock says no chords. The guide [Play with a MIDI clock](/docs/guides/play-with-a-midi-clock/#give-the-clock-a-chord-loop) has an example. On the screen, somebody can [teach or type them](/docs/guides/play-with-drums/#give-the-band-your-chords). Leave the field out of a manifest that is applied again and again, because these keys write it. |
| <span id="specclock--startat"></span>`startAt` | string | no | Starts the clock, with one bar of count-in. Set it to the present time, in RFC 3339 with an uppercase `T` and `Z`, such as `2026-12-29T20:14:07Z`. A time that is more than 10 seconds away from the present when it arrives starts nothing, so a machine that restarts doesn't start the clock. While the clock runs, another time changes nothing. Take the field away to stop the clock at the end of the bar. Pattern: `^[0-9]{4}-(0[1-9]\|1[0-2])-(0[1-9]\|[12][0-9]\|3[01])T([01][0-9]\|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z\|[+-]([01][0-9]\|2[0-3]):[0-5][0-9])$`. |
| <span id="specclock--stopimmediately"></span>`stopImmediately` | boolean | no | `true` stops the clock at once, without the rest of the bar. It counts only while `startAt` is absent. The default is `false`. |
| <span id="specclock--sequencers"></span>`sequencers` | []string | no | The names of [`Sequencer`s](https://liken.sh/midi/docs/reference/sequencers/) in the order of their rows on the screen, such as `[drums, bass, click]`. The ones that you don't name come after them, by their names. A name that no `Sequencer` has changes nothing. Every `Sequencer` that follows the clock has a row, also without this list. |

#### spec.clock.loop

Chords that go around while the clock runs. The clock says them to every [`Sequencer`](https://liken.sh/midi/docs/reference/sequencers/), with the bar of the loop, a beat before each bar. The bass plays them, and the patterns of the drums and the bass begin with the loop. If you leave it out, the clock says no chords. The guide [Play with a MIDI clock](/docs/guides/play-with-a-midi-clock/#give-the-clock-a-chord-loop) has an example. On the screen, somebody can [teach or type them](/docs/guides/play-with-drums/#give-the-band-your-chords). Leave the field out of a manifest that is applied again and again, because these keys write it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclockloop--bars"></span>`bars` | []string | no | The chords of each bar, such as `Am` or `C/E`. Two chords with a space between them share the bar, and the second one begins in the middle, on beat 3 of 4. In an empty bar, `""`, the chord before goes on. While the clock runs, a change counts from the next beat or earlier, and the loop keeps its place. |
| <span id="specclockloop--begins"></span>`begins` | [object](#specclockloopbegins) | no | The bar with which the loop begins, when that isn't bar 1. It counts for one start of the clock. After another start, the loop begins with bar 1. |
| <span id="specclockloop--learn"></span>`learn` | [object](#specclocklooplearn) | no | Is there while somebody teaches a new loop. In the bars of the first round, the clock says that the loop isn't known yet, and the bass rests. Then the chords in `heard` go around, until somebody writes them to `bars` and takes `learn` away. `bars` stays as it was until then. |
| <span id="specclockloop--listen"></span>`listen` | [object](#specclocklooplisten) | no | Is there while the clock waits for somebody to play a new loop. The clock then starts with a count-in that goes on until `enterAt` says where bar 1 begins: the click ticks each beat, and drums and bass wait. After an hour without it, the clock stops. It counts for one start of the clock. Any other start has one bar of count-in. |
| <span id="specclockloop--off"></span>`off` | boolean | no | `true` keeps the loop, but the clock doesn't say it, so the bass follows the keyboard again. A loop in `learn` is said all the same. The default is `false`. |

#### spec.clock.loop.begins

The bar with which the loop begins, when that isn't bar 1. It counts for one start of the clock. After another start, the loop begins with bar 1.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclockloopbegins--startat"></span>`startAt` | string | yes | The `startAt` of the clock at that start, letter for letter. |
| <span id="specclockloopbegins--bar"></span>`bar` | integer | yes | The number of the bar, counted from the start of the clock. |

#### spec.clock.loop.learn

Is there while somebody teaches a new loop. In the bars of the first round, the clock says that the loop isn't known yet, and the bass rests. Then the chords in `heard` go around, until somebody writes them to `bars` and takes `learn` away. `bars` stays as it was until then.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclocklooplearn--startat"></span>`startAt` | string | yes | The `startAt` of the clock at that start, letter for letter. |
| <span id="specclocklooplearn--bar"></span>`bar` | integer | yes | The first bar of the new loop, counted from the start of the clock. |
| <span id="specclocklooplearn--length"></span>`length` | integer | yes | How many bars the new loop has. |
| <span id="specclocklooplearn--heard"></span>`heard` | []string | no | The chords of the bars that are over, as `bars` has them. A bar without an entry isn't known yet. |

#### spec.clock.loop.listen

Is there while the clock waits for somebody to play a new loop. The clock then starts with a count-in that goes on until `enterAt` says where bar 1 begins: the click ticks each beat, and drums and bass wait. After an hour without it, the clock stops. It counts for one start of the clock. Any other start has one bar of count-in.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specclocklooplisten--startat"></span>`startAt` | string | yes | The `startAt` of the clock at that start, letter for letter. |
| <span id="specclocklooplisten--enterat"></span>`enterAt` | integer | no | The beat with which bar 1 begins, counted from 1 at the first beat of the count-in. When that beat is over or less than a beat away, bar 1 begins a whole number of bars later. The first beat that somebody writes counts, and a later one changes nothing. Write the chords to `bars` before it or together with it. Without `enterAt`, the count-in goes on. |

## status

How the screen, the listeners, the tuner, the chord finder, the splitter, the player, and the conductor are doing. The operator writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--listeneraddress"></span>`listenerAddress` | string | no | Where the listener serves the notes, such as `10.42.0.18:8080`. Absent while no listener runs. |
| <span id="status--sequencerlistener"></span>`sequencerListener` | [object](#statussequencerlistener) | no | The listener of what the `Sequencer`s of `spec.clock` play, for the notes in their rows. Absent while none runs. |
| <span id="status--tuneraddress"></span>`tunerAddress` | string | no | Where the tuner serves the pitches, such as `10.42.0.21:8080`. Absent while no tuner runs. |
| <span id="status--chordsaddress"></span>`chordsAddress` | string | no | Where the chord finder serves the chords, such as `10.42.0.22:8080`. Absent while no chord finder runs. |
| <span id="status--splitteraddress"></span>`splitterAddress` | string | no | Where the splitter serves its state, such as `10.42.0.19:8080`. Absent while no splitter runs. |
| <span id="status--playeraddress"></span>`playerAddress` | string | no | Where the player of the layers serves its state, such as `10.42.0.20:8080`. Absent while no player runs. |
| <span id="status--conductoraddress"></span>`conductorAddress` | string | no | Where the pod that sends the clock of `spec.clock` serves its state, such as `10.42.0.21:8080`. The screen reads the bar there. It's absent while no such pod runs. |
| <span id="status--playalong"></span>`playAlong` | [object](#statusplayalong) | no | What the splitter read from the model. Absent until it has read it, and without `playAlong` in the spec. |
| <span id="status--clock"></span>`clock` | [object](#statusclock) | no | What the clock of `spec.clock` does. Absent while the conductor doesn't answer, and without `clock` in the spec. |
| <span id="status--laststart"></span>`lastStart` | [object](#statuslaststart) | no | What became of the last start in `clock`. It stays while the conductor doesn't answer, so a new pod of the conductor doesn't act on the same `spec.clock.startAt` a second time. Absent before the first start. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `ScreenReady` is `True` while the pod of the screen is ready. `LiveReady` is `True` while the screen can show everything in `live`, with the notes of each `Sequencer` that follows the clock, and absent without that field. It stays `True` while the listener of the `Sequencer`s starts again, while a session has no audio yet, and when a `Sequencer` comes during a session, although their notes are missing then. `TunerReady` is `True` while the tuner runs and can reach the `Source` of the `Studio`, and absent without `tuner`. It is `False` with `NoPlayback` when the `Studio` has no `playback`. `PlayAlongReady` is `True` while the splitter can split a song, and absent while playing along is off. `ChordsReady` is `True` while the chord finder can hear all of its `inputs`, or none of them has sound, and absent without them. Like `TunerReady`, it is `False` with `NoPlayback` when the `Studio` has no `playback`. `TunerReady` and `ChordsReady` are `False` when a name in `inputs` isn't in the `Studio`, and the message has the name. `LayersReady` is `True` while the player can play the layers of a song, and absent without `layers`. `PadsReady` is `True` while the listener reads the port of the pads, and absent without `pads`. `ClockReady` is `True` while somebody can start the clock, and absent without `clock`. The guide [Troubleshoot a session](/docs/guides/troubleshoot/#the-screen-isnt-ready) explains the reasons. |

### status.sequencerListener

The listener of what the `Sequencer`s of `spec.clock` play, for the notes in their rows. Absent while none runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussequencerlistener--address"></span>`address` | string | yes | Where it serves the notes, such as `10.42.0.19:8080`. |
| <span id="statussequencerlistener--sequencers"></span>`sequencers` | []string | yes | The names of the `Sequencer`s that it listens to. |

### status.playAlong

What the splitter read from the model. Absent until it has read it, and without `playAlong` in the spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalong--image"></span>`image` | string | yes | The image of the model that the other fields are about. |
| <span id="statusplayalong--model"></span>`model` | string | yes | The name of the model, such as `htdemucs_6s`. |
| <span id="statusplayalong--node"></span>`node` | string | yes | The PipeWire node that carries the whole song and each of its parts, as late as they are heard. |
| <span id="statusplayalong--resourceclaimname"></span>`resourceClaimName` | string | yes | The name of the splitter's `ResourceClaim` for the `Sink`. A pod in the same namespace that uses this claim reaches the PipeWire that has the node. |
| <span id="statusplayalong--parts"></span>`parts` | [\[\]object](#statusplayalongparts) | yes | The parts of a song, in the order of the model. |

#### status.playAlong.parts[]

The parts of a song, in the order of the model.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayalongparts--name"></span>`name` | string | yes | The name of the part, such as `vocals`. |
| <span id="statusplayalongparts--key"></span>`key` | string | no | The letter on the keyboard that takes the part out and brings it back. Absent for a part without one. |

### status.clock

What the clock of `spec.clock` does. Absent while the conductor doesn't answer, and without `clock` in the spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusclock--running"></span>`running` | boolean | yes | Whether the clock runs, also in the count-in and in the last bar. |
| <span id="statusclock--beatsperminute"></span>`beatsPerMinute` | number | no | The tempo that plays. Absent while the clock doesn't run. |
| <span id="statusclock--beats"></span>`beats` | integer | no | How many beats a bar has now. Absent while the clock doesn't run. |
| <span id="statusclock--unit"></span>`unit` | integer | no | The note that is one beat now. Absent while the clock doesn't run. |
| <span id="statusclock--startat"></span>`startAt` | string | no | The last `spec.clock.startAt` that started the clock, or that failed or was refused. Absent before the first one. |
| <span id="statusclock--reason"></span>`reason` | string | no | One word for why the clock doesn't run after that start. Absent when it runs or when somebody stopped it. The guide [Troubleshoot a session](/docs/guides/troubleshoot/#the-midi-clock-doesnt-start) explains the values. |
| <span id="statusclock--message"></span>`message` | string | no | The explanation of `reason`. |

### status.lastStart

What became of the last start in `clock`. It stays while the conductor doesn't answer, so a new pod of the conductor doesn't act on the same `spec.clock.startAt` a second time. Absent before the first start.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuslaststart--startat"></span>`startAt` | string | yes | The `spec.clock.startAt` of that start. |
| <span id="statuslaststart--running"></span>`running` | boolean | yes | Whether the clock ran, or was about to, when the conductor last answered. `false` without a `reason` means that somebody stopped it. |
| <span id="statuslaststart--reason"></span>`reason` | string | no | `status.clock.reason` as it was last for that start. |
| <span id="statuslaststart--message"></span>`message` | string | no | The explanation of `reason`. |

### status.conditions[]

`ScreenReady` is `True` while the pod of the screen is ready. `LiveReady` is `True` while the screen can show everything in `live`, with the notes of each `Sequencer` that follows the clock, and absent without that field. It stays `True` while the listener of the `Sequencer`s starts again, while a session has no audio yet, and when a `Sequencer` comes during a session, although their notes are missing then. `TunerReady` is `True` while the tuner runs and can reach the `Source` of the `Studio`, and absent without `tuner`. It is `False` with `NoPlayback` when the `Studio` has no `playback`. `PlayAlongReady` is `True` while the splitter can split a song, and absent while playing along is off. `ChordsReady` is `True` while the chord finder can hear all of its `inputs`, or none of them has sound, and absent without them. Like `TunerReady`, it is `False` with `NoPlayback` when the `Studio` has no `playback`. `TunerReady` and `ChordsReady` are `False` when a name in `inputs` isn't in the `Studio`, and the message has the name. `LayersReady` is `True` while the player can play the layers of a song, and absent without `layers`. `PadsReady` is `True` while the listener reads the port of the pads, and absent without `pads`. `ClockReady` is `True` while somebody can start the clock, and absent without `clock`. The guide [Troubleshoot a session](/docs/guides/troubleshoot/#the-screen-isnt-ready) explains the reasons.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The name of the condition. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition holds. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` that the condition is about. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One word for why the condition has this status. |
| <span id="statusconditions--message"></span>`message` | string | no | The explanation, with the names and values involved. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When `status` last changed. |
