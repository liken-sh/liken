# 03, A bass that follows chords

Proposed and built on 2026-12-29. The rendering at the end has run. On a synthesizer, a program
that played chords on the keyboard's connections got the right root in 8 of 8 bars, with a melody
above. A killed container was silent in half a second, and then until the next chord. The rest
of the drills need somebody who plays.

On 2026-12-30, before anybody had played with it for an evening, we counted what the bass does
with the voicings of 46 kinds of chords, and changed four things. A chord with a ninth, an
eleventh, or a thirteenth has its root in more of its inversions. A melody note close above a
triad keeps the triad's root more often. A rolled chord gets the root of all its keys, and
counts from its first one. And five patterns got lines of their own, because they had more notes
off the kick than on it: `boogaloo`, `linear-funk`, `cowbell-funk`, `tom-groove`, and
`swung-funk`. The sections below have the rules as they are now. A test compares every voicing
with the release before, 2026.12.30-002, so that a new rule for some keys takes the root from no
others. It names the four that we accept, all of them F minor under a B flat.

[Root plan 109](../../../plans/109-many-pods-play-one-session.md) has the whole idea, and [plan
02](02-a-clock-and-sequencers.md) the clock and the kind `Sequencer`.

The click and the drums hear only the clock, so they play the same whatever anybody else does.
A bass can't. It has to know the chord, and the key of the song isn't enough for that. We'll
let a `Sequencer` hear other ports, and add a bass that follows the chord somebody holds on a
MIDI keyboard.

The chord can come from three places, and the bass is the same for all of them:

1. **A hand on a keyboard,** as on an arranger keyboard. Build 1 of this plan.
2. **A program that listens to a guitar,** learns the chords that repeat, and says each one
   before its bar. A chord is known only after the strum, so a program that reacts is always
   late. It gets a plan of its own.
3. **A program that works out the chords of a recorded song** from its guitar layer. It gets a
   plan of its own too.

## What a `Sequencer` hears

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: bass
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-bass:2027.1.5-001
  clock: desk
  plays: { synthesizer: jv-2080, channel: 2 }
  hears:
    - name: chords
      selector: device.attributes["midi.liken.sh"].vendor == "09e8"
      channel: 1
  pattern: texas-shuffle
status:
  hears:
    - { name: chords, port: machine-1-usb-09e8-0049-1-2-port-1-source }
```

`hears` is optional, and has at most 4 entries.

- **`name` says what the notes are for.** The program knows the name and the operator doesn't.
  It has only lowercase letters, and can't be `clock` or `out`, which would take the names of
  those two variables. The bass knows `chords`.
- **`selector` matches one `Source`,** by the rules of `plays.selector`. The output of another
  `Sequencer` is a `Source` with the attributes `sequencer` and `sequencerNamespace`, so a
  bass can hear the drums with no further field.
- **`channel` is optional, and the program obeys it.** The kernel's router connects ports and
  not channels.

The program gets `MIDI_DEVICE_CHORDS`, and `MIDI_CHANNEL_CHORDS` when the entry has a channel.
The manual of an image says which names it knows, and what it does without one. Our bass ends
with an error when it has no `chords`.

### From the entry to the cable

- **Each entry is one more request in the claim that the `Sequencer` has already,** with the
  entry's name. The driver makes the variable from the request's name today.
- **The clock and the output keep sharing one cable, and each entry gets its own.** Today a
  claim shares a cable only when it has exactly two devices, so three would take three cables.
  For the claim of a `Sequencer` that rule changes, and for no other claim.
- **An entry never shares the clock's cable.** The kernel would allow it. But a keyboard can
  send its own ticks, and a Program Change from its buttons would choose the bass's pattern.
- **All cables of the claim are from the second card on,** as today for any claim with a
  clock. A bass takes two. With the conductor, a click, drums, and a recorder of all three
  outputs, that is all 8 cables of the second and the third card. The guide will ask for a
  fourth card for one more program. `NoFreeCable` has to compare with what the claim needs,
  and not with zero.
- **The operator adds only the connection from the port to the entry's cable.** The router
  already does all of that for a recorder that claims a port. A bass that hears muted drums
  still gets their notes, by the same rule as a recorder.
- **When a keyboard is unplugged, the bass plays on.** Its cable gets "sustain off" and "all
  notes off", as any claim does, and `Ready` says `NoMatch`. A bass that starts without its
  keyboard waits for it.

`status.hears` keeps the port of each entry, so a second keyboard of the same model doesn't
take over. An entry on another machine is `DifferentMachines`. The operator never picks the
`Sequencer`'s own output, so an entry for that is `NoMatch`. Two new `Sequencer`s that select
each other also wait with `NoMatch`, because a port exists only once its `Sequencer` has a
machine. Nobody needs that yet.

**Without `hears`, nothing changes.** The claim, the pod, and the hashes of both stay the same
to the byte, so the upgrade replaces no program. A test has these hashes already. A change of
`hears` replaces the pod and the claim, as a change of `plays` does.

### Sound, later

An entry for the sound of a mixer would have another field in place of `selector`, and become
a request for a `Source` of `audio-operator` in the same claim. Two things are open. The tuner
reads sound through `audio-api`, without a claim, so that a session never waits for it. And a
program that only finds chords plays no instrument, so `plays` would have to allow a channel
alone. Both changes only loosen today's rules.

## How a chord travels

**A chord is held notes on a cable, and nothing else.** A key goes down, and a key goes up. A
hand and a program look the same to the bass. A person can also listen to what a program
found, by connecting its output to a synthesizer.

A program that knows the next chord needs one more thing: to say so early enough for a line
that leads there. It will do that on an entry with another name, `ahead`. **Notes on `ahead`
are those of a hand that plays exactly one bar early.** The bass uses each change one bar
later, counted in ticks, and knows until then what comes. So the chord is there before the bar
line, chords that change in the middle of a bar work too, and there's no message that we'd
have to invent.

Build 1 has only `chords`. A program can use that one as well, when it sends the chord in the
last eighth before its bar.

## From keys to a chord

| Keys that are down | What the bass follows |
|---|---|
| Three or more different notes | The chord: major, minor, diminished, augmented, sus2, sus4, and these with a seventh, or a major or minor one with a sixth. A seventh chord can do without its fifth. A ninth, an eleventh, or a thirteenth can be on top |
| Two notes, the lower one below middle C | A fifth or a fourth is a power chord. A third or a sixth is a major or a minor chord. For any other two, the lower note is the root |
| One note below middle C | That root alone, with no third |
| One or two notes from middle C up | Nothing. It's a melody |
| Notes that are no chord in this list | Nothing. The last chord stays |

- **Only a key that goes down can change the chord.** Fingers leave a chord one at a time, and
  without its C, a C major chord would be E minor for a moment.
- **The sustain pedal doesn't count.** It would pile up the notes of a melody into chords.
- **A low key that's an octave or more below one other key** is that root alone. The other key
  is a melody.
- **With three keys below middle C, the ones above it don't count.** So the left hand can hold
  a chord under a melody.
- **A triad whose next key is more than a fourth above it** is that triad. What is above is a
  melody that began on the same beat. Without this, A minor under a high G would be C6. A key
  that is closer counts too when it makes a seventh chord. Otherwise the triad stays, so E, G,
  C, and D are C.
- **A ninth, an eleventh, or a thirteenth at the bottom is another bass note,** as in C over D.
  Anywhere else it's a note on top of the chord. The lowest key decides when it can be the root,
  so C, E, G, A, and B are C, and not A minor with a ninth. A key a fifth or more below a chord
  is another bass too, as an E flat under D minor. Two shapes have two names, and we chose the
  one that people play more often: C, E, A, and D with three keys below middle C is A minor
  under a melody, and not C6/9. D, G, and C is Gsus4, and not a stack of fourths on D.
- **A melody above a chord that is still held never moves its root or its bass note.** It can
  add a seventh. The rule holds for the fewest of the lowest keys that give the chord its root,
  and needs three different notes, because two can still grow into another chord. It ends
  when one of those keys goes up, or another key goes down below the highest of them.
- **While somebody rolls a chord up, the next key is a part of it.** That's a key that comes at
  most 150 ms after the last one, above the others, while all of them are down. So B, D, F, and
  then G is G7. But no hand puts the keys of a chord down at once, and a melody can follow soon.
  So once three notes are down, a key that comes after more than twice the longest time between
  the others is a melody. For a chord with 25 ms between its keys, that's from 50 ms on, and with
  45 ms from 90 ms on. When both can't be right, the melody over a chord matters more than a slow
  roll. The price is on both sides. A melody that comes sooner gives the chord another root for 24
  of 322 notes. And a roll of a seventh chord from its third, with 25 to 70 ms between the keys at
  random, keeps the root of its first three notes in 1 of 100 cases.
- **Channel 10 doesn't count** unless `channel` says so. Pads send there, and a pad can be a
  key of the page ([`recording-operator` plan
  14](../../../recording-operator/plans/completed/14-pads-as-keys.md)).
- **Without a chord yet, the bass is silent.** The keys of the count-in, or before it, count.

**The root of the chord is the bass note, and not the lowest key.** People turn a chord around
to keep their hand in place, and a bass that followed the hand would play C, C, and B under C,
F, and G. Arranger keyboards do the same, and have ["Fingered On
Bass"](https://www.manualslib.com/manual/578817/Yamaha-Tyros5.html?page=27) as another mode.
There are two exceptions, where the lowest key is meant as the bass note:

- it's an octave or more below the next key, as when a left hand plays the bass;
- the chord above it doesn't have it, as in C over D. A seventh belongs to the chord.

When the keys have two names, such as C6 and Am7, the lowest key decides.

**When nobody holds a key, the last chord stays,** until the clock stops. This is mostly for
somebody who plays a chord on the keys and then a guitar with both hands. Short chords on 2
and 4 work for the same reason. A bass that stops after a bar would be wrong for both, and
`muted` is there for silence. Stop forgets the chord, unless its keys are still down. So a jam
doesn't begin with the last chord of yesterday.

## When a chord comes

A hand is never exactly on the beat, and the fingers of one chord land some milliseconds
apart. A chord is complete 20 ms after its last key went down. Then three rules cover every
case:

- **A chord counts from the next eighth note on.** One that comes a little early waits for its
  beat.
- **A chord that isn't complete at its eighth counts there already** when at least three of its
  notes are down and have a name. Its last key is most likely down too. Without this, a hand
  exactly on the beat would get a wrong note for 20 ms.
- **A chord that came up to 60 ms after an eighth counts from that eighth.** If the bass has
  begun a note there, it ends that note and plays the right one at once. For a rolled chord, the
  first key counts, and the bass corrects its note when the last one is there. That needs three
  different notes that are all still down, because two keys that overlap are a left hand that
  walks. If less than 60 ms of the note is left by then, the bass leaves the note alone, and the
  next one is right.

A note that sounds when the chord changes stays if its step has the same pitch in the new
chord, as from C to Cm. Otherwise the bass moves at that eighth, also in the middle of a long
note, and holds the new one for the rest of it. In a rest it does nothing until the next step,
because the silence belongs to the pattern. In a shuffle, the eighths are the swung ones.

A key of the last chord that goes up within 150 ms of the new one is no part of the new one,
when a new key is at most a fourth away from it. People go from C to A minor with one finger,
and lift the other a little late. Without this, the bass would hear C6 and stay on C. A key
that is further away is a melody, and a chord that goes up under it stays the same. When two or
more new keys went down together, they are a chord, and an old key counts as gone however late
it goes up. One finger that moves and leaves its old key down for longer than 150 ms still
makes C6. The bass corrects its note for such a finger only up to 80 ms after the eighth, and
otherwise takes the chord at the next one.

A chord that is complete counts also when nobody asks for it before the next key: in the
count-in, before Start, and between two eighths.

The bass never waits for a late hand, because then it would be late on every beat. The price is
a wrong note of up to 80 ms, and a longer one under a slow roll. The lowest string of a bass
swings 41 times a second, so that is about three swings, and **our guess is** that people hear
an attack and not a note. The numbers 20 and 60 are guesses too, and the rendering below is
there to correct them.

A chord that somebody rolls up around the beat shows what waiting would cost. Its lowest key can
be a root of its own until the others come, so the bass begins with G under G, C, and E. That's
a note of the chord that comes, and we accept it. We moved four hands in steps of 5 ms, from 100
ms before the beat to 40 ms after it. The table has the mean time with a wrong note:

| Hand | The last key counted | The first key counts | The bass also waits up to 60 ms |
|---|---|---|---|
| C rolled from the G below it, 45 ms between the keys | 75 ms | 47 ms | 38 ms, and begins 15 ms late |
| C rolled from middle C, 45 ms between the keys | 166 ms | 78 ms | 62 ms, and begins 15 ms late |
| the same low key once more | 0 ms | 0 ms | 0 ms, and begins 20 ms late |
| a power chord after another one | 15 ms | 15 ms | 12 ms, and begins 18 ms late |

So waiting would make the bass late for somebody who plays one or two keys, and save the
others 16 ms at most.

## What the bass plays

Our patterns are text, as the drums' are. In place of a drum, a line has a step of the chord:

```
# Root and octave under straight eighths. Bar 4 leads back to 1.
tempo 104

bars 1 2 3
root     8.7. 7.7. 8.7. ..7.
octave   .... .... .... 6...
bar 4
root     8.7. 7.7. 8--- ....
fifth    .... .... .... 7...
approach .... .... .... ..7-
```

- **The digits say how hard,** as for the drums. A bass also needs a length, so `-` holds the
  note.
- **The steps** are `root`, `third`, `fifth`, `low-fifth`, `seventh`, `octave`, and
  `approach`. `third` is the fourth in a sus4, and the fifth when nobody played a third.
  `seventh` is the sixth or the octave when the chord has none. After a slash chord, `root`
  and `octave` are the bass note.
- **`approach` leads to the next root** from a half step below it. That needs the next chord,
  which only `ahead` has. Without it, the step is the fifth, which fits the chord that sounds
  and also leads to it. A half step toward a chord that then doesn't come would be a mistake.
- **The root is between E1 and D♯2,** MIDI notes 28 to 39, the lowest place of each note on a
  bass with four strings. The other steps are above it, up to D♯3. `low-fifth` is below the
  root where the bass has that note, and above it elsewhere. One place for each root keeps a
  loop the same each time.
- **One note at a time.** It ends one tick before the next one begins, so its end takes no
  time on the MIDI cable at the beat.
- **The bass is silent in the count-in,** and picks its bar by the Bar Marker, as the drums
  do.

**A bass pattern has the number, the name, and the meter of the drum pattern that it goes
with.** So `texas-shuffle` on both is a rhythm section, and nobody has to learn a second list.
The first release will have three lines for each of the 8 styles. The other names say `like
texas-shuffle`, so that each of the 66 names plays something. A fill has the line that it
interrupts.

### With the drums

In build 1, the bass and the drums share the clock, the number of the bar, and patterns that
were written for each other. The bass doesn't hear the drums. The kick is already in its
pattern, and hearing it would tell the bass what it knows a moment later. An entry `kick`
makes sense once the drums play MIDI files of somebody else, or a person plays them on pads.
The spec has room for it now.

## The keyboard keeps its own sound

The connection from the keyboard to the synthesizer stays in the kernel as it is, and the bass
is one more listener on the keyboard's port. The bass writes only its own notes, on its own
channel, so it doubles none of the keyboard's. When the bass ends, the operator ends the notes
of its channel alone. So the manual will say to give it a channel that the keyboard doesn't
use, with a bass sound on it.

A synthesizer on a MIDI cable still takes 1 ms for each note. The bass, the drums, and the
hand share that cable, and the kernel decides who is first. Plan 02 measured four notes of one
beat spread over 14 ms. So the bass can come that late after the drums, or push a cymbal back.

## On the page

The bass gets a row as every `Sequencer` does in [`recording-operator` plan
12](../../../recording-operator/plans/completed/12-play-with-sequencers.md), and `[` `]` and `M` work on
it. The page could also show the chord, such as `Am7`, beside the pattern. It isn't in the
status, because a chord is a reading and not a state. The page gets the keys from the listener
already, so it can name the chord with the same Go package as the bass.

## The builds

1. **`hears` in the operator,** with the CRD, the shared cable, the conditions, and the
   manual.
2. **The program and the image `midi-operator-bass`,** with its patterns. It needs the drums'
   code that reads the clock, the text, and the time inside a tick. That moves to packages
   that both import. The click stays one file without them, because the manual builds it.

Together they are build 1 of the three ways above. Then come `ahead` and the program that
learns a progression.

## What we set aside

- **A field `chords` in the spec.** It's smaller by one line. But every new role would be a
  change of the API, and the operator would have to know music.
- **A `MidiConnection` to an input of the `Sequencer`.** The input would be a `MidiPort`, and
  any number of connections could end there. But then a bass needs two objects, nothing says
  that one is missing, and the notes of a keyboard and a kick arrive as one stream.
- **A pod with a claim of its own.** It works today without any change, and has no status, no
  mute, and no port for a recorder.
- **The name of a chord in a SysEx message.** No keyboard sends our format, and no synthesizer
  plays it.
- **The next chord on a second channel.** The operator ends the notes of a `Sequencer` on one
  channel only.
- **The key of the song as the source.** It says which seven notes fit, and not which one is
  the root now.
- **A split point that somebody can set.** Middle C is enough to begin with, and `hears` can
  get a range of keys later.
- **A bass that waits for the hand, or stops when it's gone.** The reasons are above.
- **Fixed notes in a MIDI file,** moved up and down with the root. A minor chord would then
  get a major third. Files written in C, whose notes are read as steps, can come later, so
  that people can add their own.

## How we'll prove it

**Tests on the operator** use the fake router and the fake API server. A `Sequencer` with a
keyboard gets two cables, and the keyboard's connection to the synthesizer never goes: not
when the bass starts, restarts, or is deleted. Others cover one free cable where two are
needed, an unplugged keyboard, a bass that hears itself, a restart of the operator, and the
hashes without `hears`.

**Tests on the bass** run it on two pipes in a `synctest` bubble. Tables have each row of the
chords, each inversion, the keys that must change nothing, and a chord 200, 30, and 0 ms
before the beat and 20, 60, and 90 ms after it. A test plays every pattern under all chords on
all 12 roots, and checks that no note leaves the range, that no two sound at once, and that
none stays. Another one compares the names, numbers, meters, and swing with the drums'
patterns.

**A rendering** comes before any instrument. `go test ./bass -run TestPreview
-preview <directory>` runs the real player on a simulated clock under eight chords, and writes
MIDI files with the drums. For three patterns, the hand comes on time, 40 ms early, and 40 ms
late. CI skips it. On 2026-12-29 a hand on time or early got no wrong note, and the one 40 ms
late got 60 ms of it at each bar line where the note changed.

**Drills on a real instrument,** in the order of what they'd tell us:

1. Somebody plays chords, first alone and then with drums, and says whether the bass follows
   or stumbles.
2. A melody over a chord, a pad that records, and an octave button. The bass has to stay where
   it is.
3. The keyboard's sound with and without the bass: no doubled note, and the same delay in a
   recording.
4. How far the bass is from the kick on beat 1, over ten minutes.
5. Whether E1 on the synthesizer's bass sound is really E1. Some sounds are an octave off.
6. A chord on the keys while the bass's container is killed and its pod deleted. The chord has
   to sound on. The new bass is silent until the next chord, because nobody sends it the keys
   that are down.
