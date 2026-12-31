# 23, The chords of a song in layers

Proposed and built on 2026-12-31. Nobody has played with it in a studio yet.

Somebody who records a guitar and then a second one over it has to know the chords of the first.
The live view named chords only while they sounded. The page of a song now has them over the whole
song, with the chord at the playhead and the next ones large enough to read while playing.

## Where the chords are

```yaml
kind: Song
status:
  chords:
    - take: t1
      inputs: [guitar]
      chords:
        - { name: Am, from: 960000, frames: 115200 }
        - { from: 1075200, frames: 115200 }
        - { name: C, from: 1190400, frames: 115200 }
```

- **They belong to a take, in frames of its files.** The place of a take in the song can change, and
  another take can replace a part of it. Neither changes what the chord finder heard. `inputs` says
  which tracks that was. When somebody gives the take another input with `I`, the chords of the one
  before don't count, and the finder hears the new one. `control` puts them at their places in the song each time that it draws the page.
- **They are in the status,** because a program found them. A person writes the spec of a `Song`, and
  nothing in it changes when the chords come.
- **A take without any chord has an entry too.** So nobody looks for them again.
- **A place without a sure name has an entry without `name`.** The status keeps it apart from a silence,
  and a program that reads it can tell them apart. The page shows nothing at either.

## Which layer they come from

The first one from the top that isn't deleted, that has a chord with a name, and whose take has an input
in `spec.chords.inputs` of the `Recorder`. Its row says `chords`. The list already said whose
chords a studio wants to see, and somebody who disagrees changes it. A mute changes only what people
hear, so it doesn't change the chords.

While the finder still hears the new take of that layer, the page has no chords. The ones of the
next layer would otherwise be there for some seconds after each take.

## How they are found

`control` asks the chord finder with `GET /chords` after each take, one take at a time, and writes the
status. The request names the session, the tracks, and the stretch, and the finder reads the files.
It uses the same ear and net as for the live view, with two things that it doesn't have there: all of
the sound that comes after a chord, and the beats of the click. A chord begins on a beat when
it's within a tenth of a second of one, because the ear knows a place no better than that. In a
take without a click, or with a break, each chord stays where the ear heard it.

**The finder's pod has the outbox, read-only, and only with `spec.layers`.** We considered two other
ways:

- **The player sends the sound.** It has the files already. But the manual promises that no port of the
  recorder or the player hands out sound, and that is worth more than one mount.
- **The finder has the archive too.** Then old sessions could have chords. But a pod waits for all of
  its volumes, so a file server that is away would take the chords of the live view with it.

So a take has chords only when the finder heard it before its session was in the archive. A
search that began before that still ends, also when somebody presses `esc` right after the last take. Names of
sessions and tracks are checked, and `os.Root` keeps each file inside the outbox.

**A claim that one node can have decides where the finder runs.** With `ReadWriteOnce`, a finder on
another node would keep the claim from the next recorder. So it has a required affinity to the node with
the audio interface, and waits when that node is full. With `ReadWriteMany`, nothing changes. With
`ReadWriteOncePod`, it goes without the outbox. While nobody knows the node, the pod keeps what
it has, because each change of it interrupts the live view.

A failure that can pass, such as a file that doesn't have all of the take yet, is tried again
after 2 to 30 seconds, and 8 times at most when the finder says so itself. A
take that takes longer than 9 minutes gets one more try, so it never keeps the others from their chords for long. A failure that can't pass
goes to the log, and the next address of a finder is asked again. The song, the player, and
the keys never wait for any of it.

## The page

Five drawings came before the code. What we kept:

- **The large line,** as for the chord loop of the live view, because that is what a player looks at.
- **A timeline at the scale of the layers,** above them. The tuner's chart is lower to make room, so no
  row moves when the chords come.
- **A row of names is always the true sequence.** Names at their places don't fit in a song of three
  minutes, and leaving some out would make a wrong chart. Then each section has the row that goes
  around in it, once, in a box. The box says that it is no place in the song, and `…` stands for
  chords that aren't written there.
- **Where nobody is sure, nothing is there,** as on the live view. A `?` would
  ask for a look and help nobody to play. The large line keeps the place empty, because the
  chord after it would otherwise look like the next one. In a box, the place is a `…`, and a row that goes
  around ends there, because a round with an unknown chord proves nothing.
- **No name is smaller than 32 px,** and none touches another one.

## Not in this plan

- **The parts of `Sequencer`s in a song.** Nothing in a `Song` says what they play yet.
- **Correcting a chord with the keys.** `kubectl` can't do it well either, because the status is the
  program's.
- **Chords again with a better net.** A take keeps the ones that it got.
