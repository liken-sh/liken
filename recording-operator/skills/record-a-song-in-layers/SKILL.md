---
name: record-a-song-in-layers
description: "Record a song one part at a time with the keyboard of a Recorder's screen: a guitar, then a voice over it, then a bass, each one played over the ones before. Covers spec.layers of a Recorder, two mixer channels that are fed from USB, the click, its tempo and the count-in, new takes and new layers, names of songs and layers, deleting a layer, sections such as verse and chorus, the chords of the whole song, mute and solo, opening an old session as a song, headphones, the files, and measuring the round trip with recorder measure and a cable. Use when somebody wants to overdub, multitrack, or build up a song alone, when a layer sounds late, when a take got the wrong input, when a layer should go or come back, when nobody hears the layers, or when the page of a song shows a message."
---

This skill is the guide at https://liken.sh/recording/docs/guides/record-a-song-in-layers/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Record a song in layers

When you finish this guide, you can play a guitar, sing over it, and then add a
bass, and hear everything that you played before while you play. You need only
the keyboard of the studio.

You need:

- a [`Recorder` with a screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/). A
  layer can be any input that its sessions record;
- a mixer with USB playback that is a
  [`Mixer`](https://liken.sh/studio/docs/guides/connect-a-mixer/), with two
  channels that nothing is plugged into. The earlier layers and the click come
  back on them. If you [play along to a song](https://liken.sh/recording/docs/guides/play-along/), you can
  use the same two;
- on the machine that has the mixer, a quarter of a processor and 128 MiB of memory
  that no other pod requests;
- an outbox and an archive whose access mode isn't `ReadWriteOncePod`, because one
  more pod reads them;
- `audio-operator` with a `DeviceClass` for playback, which
  [its install guide](https://liken.sh/audio/docs/guides/install/) calls
  `audio-sink`.

## 1. Name the playback

The program that plays the layers needs an entry in the
[`playback`](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on)
of the `Studio`, with two USB channels of the mixer. If you have one to play along
to a song, use that one:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
  namespace: music
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 5, name: guitar }
        - { number: 6, name: bass }
        - { number: 11, name: vocal }
  playback:
    - { name: computer, mixer: rack, channels: [15, 16] }
```

The sessions have to record from the same mixer. Two interfaces have two clocks,
and the layers would drift apart.

On the mixer, switch the inputs 15 and 16 to USB, as
[Set the mixer](https://liken.sh/studio/docs/guides/describe-the-wiring/#set-the-mixer)
shows, and turn their faders up. These faders set how loud you hear the layers.
All layers and the click share them.

## 2. Turn it on

Add `layers` to the `Recorder`:

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recorder
metadata:
  name: practice
  namespace: music
spec:
  studio: practice-room
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
  screen:
    resourceClaimTemplateName: practice-screen
  layers:
    playback: computer
```

Then wait for the player, the pod that plays the layers:

```sh
kubectl -n music wait recorder/practice --for=condition=LayersReady --timeout=2m
kubectl -n music get recorder practice -o jsonpath='{.status.conditions[?(@.type=="LayersReady")].message}{"\n"}'
```

Read the message also when the condition is `True`, because it ends with the
warnings about the mixer. When the mixer mutes the playback while a song plays, the
screen says so too, as in `You can't hear the layers or click because computer is muted
at the mixer`. If it doesn't become `True`,
[The layers of a song don't work](https://liken.sh/recording/docs/guides/troubleshoot/#the-layers-of-a-song-dont-work)
has every reason. If a `NetworkPolicy` in the namespace denies incoming traffic,
[let the operator and the screen reach the player](https://liken.sh/recording/docs/guides/install/#let-the-operator-and-the-screen-reach-the-player).

Now [measure the round trip](#measure-the-round-trip) once. You can record without
it, but each layer can then be some milliseconds late.

## 3. Record the first song

The foot of the screen shows the keys that help most now. `/` shows all of them,
and closes the list again.

1. The screen begins with the live view, which shows the room as it sounds now. On
   Ready, press `enter`. The screen lists your songs and the last sessions. Go to
   `new song` with `↑`, and press `enter`.
2. The first row is the click. Tap the tempo with `B`, or change it with `-` and
   `=`. `enter` lets you hear it, and stops it again.
3. Press the space bar. The recorder starts, which takes some seconds the first
   time. Then a big number counts one bar. **Play on the next 1.**
4. Press the space bar to stop. The new row has the name of the input that you
   played, such as `guitar`, or of both when you sang and played at once.
5. Press `enter` to listen. When you stop, the song goes back to the place where
   you started.
6. If you want to play it again, press `backspace`. That records a new take of the
   selected layer, and keeps the one before. During a take, `backspace` keeps what you
   played and counts in again.
7. Press the space bar to record the next layer over it. This take ends by itself
   when the other layers are over and you have played nothing for 4 seconds. You
   can also stop it with the space bar.
8. Press `esc` when you are done. The first press ends the recording of the room,
   and the second one closes the song and shows the live view.

**The room is recorded from the first take until you press `esc`,** also between the
takes, so that the next one can start at once. The screen has a thin red frame all
that time, and a thick one during a take. If you forget it, the recording ends after
30 minutes without a key, a take, or a sound above -45 dBFS. The drums of a
[`Sequencer`](https://liken.sh/recording/docs/guides/play-with-drums/) don't count as a sound while nobody
plays the keyboard of the same synthesizer. The screen knows that only with
[`live.notes`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays).
Without it, every sound of the synthesizer counts as somebody who plays, and the
recording and a take go on until you stop them. The time limit of the `Recorder`,
`maxDuration`, applies too.

**The screen hears only the keyboards in
[`playedFrom`](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi).**
If a `Sequencer` plays drums on a synthesizer and you play the synthesizer's own keys, the
screen takes your sound for the drums, and a take can end while you play. To prevent that,
add the synthesizer's own MIDI output to its `playedFrom` in the `Studio`, with a name such
as `own-keys`. The screen and each session then need another
[virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables) for
it, and a session can save these notes twice, under both names. The screen can't hear a
keyboard that is plugged into the synthesizer itself. Plug it into the computer and add it
to `playedFrom`, or mute the `Sequencer`.

## The keys of a song

A key is a place on the keyboard. On a keyboard with another layout than the US
one, it is the key at the place where a US keyboard has the letter.

| Key | What it does |
| --- | --- |
| space | Records a new layer from this place, or stops. In a count-in in which you played nothing, it cancels the take. |
| `enter` | Listens from this place, or stops. |
| `backspace` | Records a new take of the selected layer. During a take, it starts over. |
| `↑` `↓` | Selects another row. |
| `←` `→` | Moves by a bar, or by a second in a song without a tempo. Hold it to go faster. |
| shift with `←` or `→` | Goes to the section before or after. |
| `home` | Goes to the start. |
| `F` | Puts a [section](#sections-and-a-part-of-a-take) here. On a section, it gives it the next name. |
| shift with `F` | Removes the section here. |
| `N` | [Names](#names) the selected layer. In the list, it names the selected song or session. |
| `delete` | [Deletes](#delete-a-layer) the selected layer. The same key right after that brings it back. |
| `1` to `0`, and with shift | Mutes the layer with that number, or ends its mute. With shift, the digits are the layers 11 to 20. |
| `M`, `S` | Mutes the selected row, and puts the selected layer in solo. |
| `C` | Mutes the click, or lets you hear it. |
| `-` `=`, `B`, `R`, `K`, `G` | [The click](#the-click). |
| `T`, `X`, `I` | [The take of the selected layer](#takes): the next one, throw it away, another input. |
| `esc` | Ends the recording of the room, and then closes the song. |

During a take, only the space bar, `backspace`, `↑`, `↓`, and the keys for mute,
solo, and the click work.

With [`spec.pads`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key),
you can record a song without putting the guitar down. The usual pads have `space`, `enter`,
`backspace`, `B`, and `esc`, and the picture at the foot of the screen says what each one does
now. While the room is recorded, the square of `esc` says `stop saving` in red. A second hit
closes the song. A song has its own click, so opening one stops the drums of the room. While they
play, the squares of the list say `open, stop drums` and `record, stop drums`. During a take, `esc` does nothing, so a hit beside `stop` can't end more than you
want.

### Takes

Every attempt with sound becomes a numbered take. Nothing deletes one.

- **`T`** plays the next take of the selected layer.
- **`X`** throws the take away, and the layer plays the last one that is left. A
  second press brings it back.
- **`I`** gives the take another input. The page chooses the input that got
  loudest, and each one that was nearly as loud for some seconds. That can be wrong
  when a microphone hears a neighbor. After a take with a voice and a guitar, the
  first press leaves only one of them. Press `I` until the row has the right ones.
  That works later too, because all inputs were recorded. With `live.notes`, a
  synthesizer that only a `Sequencer` played is the input if nothing else had a sound.

A take that nobody played isn't one, and the header says
`nothing was heard, no take`.

### Names

`N` opens a field in the place of the name. Type the name and press `enter` to save
it, or `esc` to keep the old one. In the list of the songs, `N` names the selected
song or session. An old session that gets a name becomes a song and opens.

- **While the field is open, the space bar types a space and doesn't record.** The
  header says `Naming`. The field doesn't open in a take or while you listen, and the
  recording of the room goes on.
- **The field closes after 30 seconds without a key,** and when you unplug the
  keyboard. Then nothing is saved, and for 2 seconds no key does anything, because you
  can still be typing.
- **You don't have to wait for the field.** When `N` opens it, the letters that you type
  right after the key are in the name.
- **An empty name** takes yours away. The song then shows only its date, and the layer
  has the name of its input again.
- A name has at most 63 characters, and only the ones that a US keyboard prints. A
  letter such as `ß` needs [`kubectl`](#what-is-saved).

Everybody who can read the `Song` can read its names. If you type a password by mistake
and save it, change the name and also the password. No name is ever in a log.

### Delete a layer

`delete` takes the selected layer out of the song. Its row stays, with the word
`deleted`, until you press the next key. Until then, `delete` brings it back. After
that, `kubectl` still can, because the `Song` keeps the layer and all of its takes. Find
its place in the list, which starts at 0, and set `deleted` to `false`:

```sh
kubectl -n music get song practice-2026-12-28-200100 -o jsonpath='{range .spec.layers[*]}{.name}{" "}{.deleted}{"\n"}{end}'
kubectl -n music patch song practice-2026-12-28-200100 --type=json -p '[{"op":"replace","path":"/spec/layers/1/deleted","value":false}]'
```

If you delete the only layer, the song keeps its name, its click, and its sections. The
next layer then decides the tempo again.

To throw away only the last take of a layer, use [`X`](#takes).

### Sections, and a part of a take

Go to a place, or press the key while you listen, and put a section there with `F`. In
a song with a tempo, it goes to the nearest bar. The next presses of `F` at this place
name it `verse`, `chorus`, `bridge`, `solo`, `intro`, and `outro`, and then it has only
its letter again. A name that you wrote with `kubectl` stays. Shift with `F` removes the
section. While you listen, `F` only puts sections, and it does nothing near one that is
there already. The screen names the key only where it does something.

To play only the chorus again, go to its section, select the layer, and press
`backspace`. You hear the old take during the count-in, and the new one replaces it
from the start of the section to your last sound. After that, the old take goes on.

### The chords of the song

The page can show the chords over the whole song, so that you can play a second guitar or a bass
to them. Name the inputs that have chords, such as the guitar, in
[`spec.chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/):

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"chords":{"inputs":["guitar"]}}}'
```

Some seconds after a take with such an input, its chords are on the page:

- **The large line has the chord at this place and the next ones.** It moves on with the song. The
  thin line below the first name is full when the next chord comes.
- **Above the layers is the whole song,** with a line for each chord and the names over them. In a
  long song, they don't all have room. Then a box over each section has the row of chords that
  goes around in it, once, such as `Am F C G`. A `…` in a box stands for chords that aren't written there.
- **Where the chord finder isn't sure, nothing is there.** The large line has an empty place, and the
  thin line above the layers has a gap, as for a silence. In a box, such a place is a `…`.
- **A name such as `A5`** is a chord on A, and the chord finder can't tell major from minor.

The chords come from one layer, whose row says `chords`. It's the first one from the top that has
any and whose input is in the list, also when it is muted. To see those of another layer, take the
input of the first one out of the list, or delete that layer. If a take replaces a part of
another one, the chords change in that part.

**The chord finder hears each take once, right after it.** On a laptop, that takes 2 to
5 seconds for each minute of playing. It reads the files in the outbox, so a take has no
chords in these cases:

- It was recorded before `spec.chords.inputs` had its input, and its session is in the archive by
  now. For the same reason, an old session that you open as a song has none. Its
  [`chords.yaml`](https://liken.sh/recording/docs/guides/record-a-session/#the-chords-of-a-session) can have them.
- The chord finder didn't run until the session was in the archive.
- You gave it [another input](#takes) after its session was in the archive.

The chords are in the status of the `Song`, with their places in the files:

```sh
kubectl -n music get song practice-2026-12-28-200100 -o jsonpath='{range .status.chords[*]}{.take}{": "}{.chords[*].name}{"\n"}{end}'
```

### Mute and solo

Mute and solo change what you hear, and nothing else. While a layer is in solo, you
hear only the layers in solo, also the muted ones among them. The click goes on. A
layer that you just played isn't muted, and joins a solo that is on.

An input that you
[muted on the live view](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#mute-an-input-of-the-mixer)
stays muted in a song. The row of the new layer then shows the mute. While you
record a new layer, `M` on its row ends the mute.

### The click

| Key | What it does |
| --- | --- |
| `B` | Tap the tempo, at least twice. |
| `-` `=` | Makes the click slower or faster by 1, and with shift by 10. It goes from 40 to 240 beats per minute, and in 6/8 to 480. |
| `R` | The beats of a bar: 4/4, 3/4, 6/8, or 2/4. In 6/8, a click is an eighth. |
| `K` | The count-in: 1 bar, 2 bars, or off. |
| `C` | Mutes the click. You still hear the count-in. |
| `G` | Goes back to the tempo that the layers were played to. |

The first layer decides whether the song has a tempo. It has one when you heard a
click or a count-in. If you mute the click and turn the count-in off before the
first take, the song has none, and 4 seconds of silence come before each take after
that.

**Another tempo moves only the click.** The layers play as you played them. The row
of the click then shows both tempos.

## Use headphones for microphones

You hear yourself through the mixer, and the layers come back through it. The
click is in no file. But a microphone records what it hears in the room, and that
includes the layers and the click from a loudspeaker. Nobody can take them out
later.

- **With a microphone in the room, use headphones.** For a voice, an acoustic
  guitar, or drums, turn the loudspeakers down.
- **With a cable into the mixer, loudspeakers are fine,** as for a synthesizer, or a
  bass without an amplifier. Mute the open microphones on the live view if you want.
  They are recorded all the same, and a layer has only the input that you played.

## Open an old session as a song

The list also has the last 8 sessions that are in the archive and belong to no
song. When you open one, each input with sound becomes a layer. That can take a
moment. The space bar opens it and records the next layer as soon as it is ready,
and the header says `Starting` until then.

Nothing is written until you change something or record a take. From then on, it is
a song in the list, with the date of the session. A change that you make before the
layers are there waits for them, and the header says
`Not saved yet: looking for the inputs`. If you close the song before that, the change is
lost.

If you played to [a MIDI clock](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#record-a-jam), the song
has its tempo, a click, and its bars. It begins with the bar in which the first sound is, and
the click is [together with the recorded drums](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#record-a-jam)
if they are clear in a track.
Press `M` on the click if the drums are enough. A session in which the clock changed its
tempo or its meter, or started twice, has no bars, and neither has one without a clock.

If nothing was heard in the session, it has no layers and the header says so. Then
nothing is written before your first take, and a name that you typed is saved with it.

## What is saved

An evening is one session, a `Recording` such as `practice-2026-12-28-200100`. It
goes to the archive as [every session](https://liken.sh/recording/docs/guides/record-a-session/#5-find-the-files)
does, with all of the inputs from the first take to `esc`. It takes the same space
as any session of that length, and it doesn't save a song that you
[play along to](https://liken.sh/recording/docs/guides/play-along/#what-a-session-saves).

The song is a [`Song`](https://liken.sh/recording/docs/reference/songs/), which has no sound of its own. It
says which stretch of which session each take is:

```sh
kubectl -n music get songs
```

- **Keep the files of the sessions.** A layer whose files are gone is silent. You
  can delete a `Recording` that is archived, because the `Song` remembers its
  directory.
- **To find the takes without the cluster,** read `song.takes` in the
  `session.yaml` of the session. `from` and `frames` are the stretch of the tracks,
  and `at` is its place in the song, all in samples. It has the takes as they were
  at the end of the session, without the ones that you threw away and the ones of a
  deleted layer. Later changes are
  only in the `Song`.
- **Before you go back to an older version, save the songs** with
  `kubectl -n music get songs -o yaml > songs.yaml`. An older version shows no sections
  and shows deleted layers again, and the first change of a song there can remove its
  sections and what was deleted from the `Song` for good.
- **Leave a `Song` out of a repository that Flux applies.** Each apply would take
  back what somebody did with the keys.

`kubectl` can write any name, also with characters that the keys can't type. The first
layer is number 0:

```sh
kubectl -n music patch song practice-2026-12-28-200100 --type=merge -p '{"spec":{"title":"Straße am Hafen"}}'
kubectl -n music patch song practice-2026-12-28-200100 --type=json -p '[{"op":"replace","path":"/spec/layers/0/name","value":"rhythm guitar"}]'
```

## Measure the round trip

The converters and the USB of the mixer take some milliseconds that no program can
know. Measure them once with a cable, and again after you change the mixer or its
sample rate.

**Do this while no session runs and no song is open.** The command plays eight short
chirps on the return, and a session would record them.

1. Connect an output of the mixer that has the playback in it to a free input, such as
   input 5. Turn off the phantom power of that input, **and mute it on the mixer**.
   Otherwise its sound goes out again, and the loop can howl. Turn the loudspeakers
   down.
   From a headphone output, use a mono cable, such as a guitar cable. The chirps are the
   same on the left and the right, and with a stereo cable a balanced input cancels them.
2. Print the claim, the image, and the arguments of the player:

   ```sh
   kubectl -n music get deployment practice-player -o jsonpath='{.spec.template.spec.resourceClaims[0].resourceClaimName}{"\n"}{.spec.template.spec.containers[0].image}{"\n"}{.spec.template.spec.containers[0].args}{"\n"}'
   ```

3. Put them into this pod. `--source-node` and `--return` are the same as in the
   arguments of the player. `--in` is the channel that the cable goes to, with its
   `number` in the `Studio`:

   ```yaml
   apiVersion: v1
   kind: Pod
   metadata:
     name: measure-round-trip
     namespace: music
   spec:
     restartPolicy: Never
     resourceClaims:
       - name: sink
         resourceClaimName: <claim>
     containers:
       - name: measure
         image: <image>
         args: [measure, --source-node, <node>, --return, "15,16", --in, "5"]
         resources:
           claims:
             - name: sink
   ```

4. Apply it, and read the result. It takes less than a minute:

   ```sh
   kubectl -n music wait pod/measure-round-trip --for=jsonpath='{.status.phase}'=Succeeded --timeout=1m
   kubectl -n music logs measure-round-trip
   ```

   ```json
   {"roundTrip":"6.08ms","bursts":8,"spread":"0.04ms"}
   ```

   If the pod fails, its log says why. Most often too few of the chirps came back,
   so check the cable, the fader of the return, and the gain of the input.

   **Measure about five times,** and delete the pod before each one. A card can start
   its sound a little earlier or later each time. On one USB mixer, the results were
   up to 1 ms apart. Take the middle between the lowest and the highest.
5. Write the result into the `Recorder`, or into its manifest if Flux owns it. Then
   delete the pod, remove the cable, and end the mute:

   ```sh
   kubectl -n music patch recorder practice --type=merge -p '{"spec":{"layers":{"roundTrip":"6.08ms"}}}'
   kubectl -n music delete pod measure-round-trip
   ```

The next take uses it. The takes that you have stay where they are.

## When the page says that something is wrong

| The page says | What to do |
| --- | --- |
| `Layers may be slightly out of time until you measure the round trip` | [Measure it](#measure-the-round-trip). The page says it once for each start of the screen. |
| `This take may be slightly out of time` | The player hasn't compared its clock with the recorder's yet, so the take can be some milliseconds late. It is saved. Listen to it, and record it again if it is late. |
| `Take canceled`, with a reason | Nothing of it is in the song. The recorder or the player wasn't ready in 20 seconds, the last session was still finishing, or another session has the mixer. When that is over, press the key again. |
| `You can't hear the layers`, with a reason | The player doesn't work. Until it does, only `esc` works in the song. A take that runs goes on until you press the space bar. Look at [`LayersReady`](https://liken.sh/recording/docs/guides/troubleshoot/#the-layers-of-a-song-dont-work). The space bar of the live view still records a session. |
| `Your take isn't in the song yet`, or `Your take couldn't be added to the song`, with a reason | The sound is saved, and the screen tries again until the API server has the take. Names and sections that you write meanwhile wait for the take, also when you close the song. They get into the song after it, or the screen says why not. Leave the screen running until the message is gone. |
| `files missing`, in the row of a layer | The files of its session aren't in the outbox or the archive, so the layer is silent. |
| `Name not saved`, with a reason | The field closed by itself, and the old name is still there. Press `N` and type it again. |
| `Name not saved: somebody else changed it`, or the same for a section | Your change waited for a take that the API server didn't have. Meanwhile, somebody gave the song, the layer, or the section another name, or took it away. The song keeps what they wrote. |
| `That didn't go through. Try again` | The API server didn't answer in 5 seconds, or a mute, a tempo, or another key waited too long behind a take. What the key did isn't in the song. If you brought a deleted layer back, its row is still there for the next try. |
| `Nothing was heard in this session. Its name is saved with your next take` | The old session has no layers, so there is no song yet. Record a take, or leave the page and the name is gone. |
| `Not saved` in the header of an old session | Your change waits until the page knows which inputs have sound, and the foot says why that doesn't work. |
| `The recording stopped during your take` | Somebody ended the session, or it reached its time limit. What you played until then is a take. |
| `Recording stopped after 30 minutes without playing` | The song is still open. The next take starts another session. |
| `Couldn't tell which inputs have sound`, with a reason | The old session has no layers yet. The archive or the player doesn't answer. |

## Turn it off

Remove `layers`. The operator removes the player, and the page of the songs is gone.
Every `Song` and every file stays:

```sh
kubectl -n music patch recorder practice --type=merge -p '{"spec":{"layers":null}}'
```

If Flux or `kubectl apply` owns the manifest, take `layers` out of it.
