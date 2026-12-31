# 14, Pads as keys

Built on 2026-12-29. These drills haven't run, because they need a real MIDI keyboard:
the numbers of its pads, a layer recorded from the pads alone, and hits of pads next to
each other.

Somebody with a guitar in their hands has a computer keyboard for the page, and a MIDI
keyboard with 8 pads beside it. A pad is easier to hit than a key. We'll let a pad do what
a key does.

In a room with `spec.live.notes`, the listener already reads that MIDI keyboard, and
`control` gets each note from it with its time. So this needs no new program, and in that
room no new claim and no new cable.

## The design

```yaml
kind: Recorder
spec:
  pads:
    port: keys          # a name in the Studio's playedFrom
    channel: 10
    keys:
      - { note: 40, key: space, label: "5" }
      - { note: 41, key: enter, label: "6" }
      - { note: 42, key: backspace, label: "7" }
      - { note: 43, key: j, label: "8" }
      - { note: 36, key: left, label: "1" }
      - { note: 37, key: right, label: "2" }
      - { note: 38, key: b, label: "3" }
      - { note: 39, key: "]", label: "4" }
```

The list above is the default, so `port` and `channel` are enough for a keyboard whose pads
send 36 to 43 from the lower left. On the pads it looks like this:

| | | | |
|---|---|---|---|
| record, stop | listen, stop | take again | jam |
| back a bar | on a bar | tap | next pattern |

`j`, `[`, and `]` do nothing until [plan 12](12-play-with-sequencers.md) is built. `b` taps the
tempo in a song today, and on the main page it is the bass of the phone's song, as on the
keyboard.

- **A pad is a key, and nothing more.** Its press goes into the queue of the keys with the
  page that is open. So every rule for a key holds: a second press right after a stop does
  nothing, a key for another page does nothing, and a pad whose key does nothing now does
  nothing.
- **Space from a pad is a space bar.** The queue never drops it, and a full queue doesn't
  either.
- **A press acts at once or never.** `control` takes only a note that began less than a
  second before it arrived, and after the `now` of the connection's first line. The start is
  translated with `remoteClock`, because a line that waited in the network looks new by its
  own clock. A late `space` could otherwise start or end a session.
- **A connection whose clock is in doubt ends.** The age of a hit is only as good as the
  line that `remoteClock` learned from. So the first line has to come within 250 ms of the
  request, and when a later line shows that the clock was off by more than that, as after a
  machine slept, `control` connects again. Until then no hit counts.
- **A hit belongs to the page that was open at its start.** A hit takes longer than a key to
  arrive, so the queue remembers the page before the open one and when that changed.
- **One hit is one press.** Of pads that begin within 50 ms, one counts: the hardest of those
  within 10 ms of the first. A pad beside `space` that sounds along would otherwise undo the
  protection against a second press, or win because the keyboard sends it first. The listener
  sends its line at the first note, and the next one up to 20 ms later, so `control` waits 40 ms.
  Pads without a key count here too: a hard hit on a drum beside `space` records nothing.
- **A pad doesn't repeat** while somebody holds it.
- **A roll is one hit,** for the keys that begin, end, or throw away something: `space`,
  `backspace`, `delete`, `x`, and `j`. Many keyboards repeat the note of a held pad, and people
  drum on pads. A second hit within 0.7 s of the one before does nothing, whether that one
  counted or not. The arrows, `b`, `[`, `]`, and the mutes take each hit, because people hit
  them fast on purpose. So does `enter`, because two quick ones open the songs and then a song.
- **A hit that a key overtook does nothing.** A hit can come up to a second late. When
  somebody pressed a key since, the hit was for what the page showed before, and could end a take
  that the space bar just began.
- **`space` from a pad is never lost without a word.** On the live view, no other key begins
  something that a space would end, so a late hit counts there. After a space from the computer
  keyboard it doesn't, because that was the second try of the same person. On every other page
  it does nothing, and a message says so.
- **While somebody types a name** ([plan 11](11-names-and-sections-of-a-song.md)), the pad
  for `space` closes the field, saves nothing of the name, and records. Nobody types with a
  pad, and what they play next is worth more than half a name. The other pads do nothing. So
  a press says that it came from a pad. For 2 seconds, the keyboard then takes only the space bar,
  because the next letter of the name could throw a take away. The space bar has to end what
  the pad began.
- **A mapped pad isn't music.** Its notes don't show on the page, don't light it as somebody
  who plays, and don't name a layer. A press lights a dark screen as a key does. The
  session's MIDI file still has the notes, because the recorder saves what the port sent. This
  is about the notes: a pad that a synthesizer plays is heard, and its sound counts as any
  other.
- **A tap counts at the start of its note,** and not when the line came.
- **The help of a page** shows the pad beside its key, by its `label`, which is what is
  printed on it: `pad 5`. People don't know the notes of their pads, and the printed numbers are
  often other ones. A pad without a label is `note 40`.

**When the pads don't work, the page says so.** Otherwise somebody hits "record", plays, and
nothing is saved. When the listener is silent or its port has no device for 2 seconds, the
header has the label `the pads don't work`, as it has `no keyboard` today, and `PadsReady` says
why. The computer keyboard works as before.

It is only a label, and no message at the foot. A message takes the place of the keys, and a
MIDI keyboard can be off for days while somebody works with the computer keyboard. For the same
reason, the label doesn't keep the screen lit and doesn't light a dark one. It is there when a
key lights the screen.

`port` is the name in `playedFrom`. When two devices have it, `PadsReady` is `False` with
`PortAmbiguous`. `key` is a name that the pages know, and `j`, `[`, and `]` get theirs now. The
digits can't be used.

With `spec.pads` and without `spec.live.notes`, the listener claims only the port of the
pads, which takes one cable. No note then shows on the page or lights it, and `LiveReady`
stays absent. Without `spec.pads`, nothing changes.

## Pads that also play

A pad sends a note, and the router takes it to the synthesizer. In Patch mode most
synthesizers play only one channel, so nobody hears it. With a drum part on channel 10,
"record" would also be a drum. Then the drum part gets another channel, and a `Sequencer`
plays it there, or the pads get a channel that nothing plays. Another bank of pads helps only
when it has a channel of its own, because a drum part plays most notes. The guide says so, and
how to see which notes a pad sends. `channel` has no default, so nobody gets 10 without
writing it.

## What we set aside

- **A program of its own that writes the objects.** What space does depends on the page, on
  a take that runs, and on the session. All of that is in `control`, and a second copy of
  those rules could lose a take.
- **Names for the actions, such as `record`.** A key means something else on each page. The
  key is the honest name.
- **Knobs for the tempo or the levels.** A knob has a position, and the tempo doesn't follow
  it back. They come with the pods that make sound (root plan 109).
- **A foot switch.** One that acts as a keyboard with a space bar works today. One that is a
  pedal of a MIDI keyboard sends a controller and not a note, and can come next.

## How we'll prove it

The tests press each pad on each page of `pagekeys_test.go`, and the result has to
be the one of the key. In a room with a fake listener, other tests send an old note, a note of before the connection, the
same line twice, and a pad while a name is typed. On a real keyboard, we'll check the
numbers of the pads, record a layer from the pads alone, and hit pads next to each other
to see whether one also triggers its neighbor.
