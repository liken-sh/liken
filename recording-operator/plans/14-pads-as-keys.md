# 14, Pads as keys

Proposed on 2026-12-29. Nothing is built.

Somebody with a guitar in their hands has a computer keyboard for the page, and a MIDI
keyboard with 8 pads beside it. A pad is easier to hit than a key. We'll let a pad do what
a key does.

In a room with `spec.live.notes`, the listener already reads that MIDI keyboard, and
`control` gets each note from it with its time. So this needs no new program, and there no
new claim and no new cable.

## The design

```yaml
kind: Recorder
spec:
  pads:
    port: keys          # a name in the Studio's playedFrom
    channel: 10
    keys:
      - { note: 40, key: space }
      - { note: 41, key: enter }
      - { note: 42, key: backspace }
      - { note: 43, key: j }
      - { note: 36, key: left }
      - { note: 37, key: right }
      - { note: 38, key: b }
      - { note: 39, key: "]" }
```

The list above is the default, so `port` and `channel` are enough for a keyboard whose pads
send 36 to 43 from the lower left. On the pads it looks like this:

| | | | |
|---|---|---|---|
| record, stop | listen, stop | take again | jam |
| back a bar | on a bar | tap | next pattern |

`j` and `]` do nothing until [plan 12](12-play-with-sequencers.md) is built. `b` taps the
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
- **One hit is one press.** Of pads that begin within 50 ms, only the first counts, and in one
  line the one that was hit hardest. A pad beside `space` that sounds along would otherwise
  undo the protection against a second press.
- **A pad doesn't repeat** while somebody holds it.
- **While somebody types a name** ([plan 11](completed/11-names-and-sections-of-a-song.md)), the pad
  for `space` closes the field, saves nothing of the name, and records. Nobody types with a
  pad, and what they play next is worth more than half a name. The other pads do nothing. So
  a press says that it came from a pad.
- **A mapped pad isn't music.** Its notes don't show on the page, don't light it as somebody
  who plays, and don't name a layer. A press lights a dark screen as a key does. The
  session's MIDI file still has the notes, because the recorder saves what the port sent. This
  is about the notes: a pad that a synthesizer plays is heard, and its sound counts as any
  other.
- **A tap counts at the start of its note,** and not when the line came.
- **The help of a page** shows the pad beside its key.

**When the pads don't work, the page says so.** Otherwise somebody hits "record", plays, and
nothing is saved. While the listener is silent or its port has no device, the page says
`The pads don't work` where it says today that no keyboard is there, and `PadsReady` says
why. The computer keyboard works as before.

`port` is the name in `playedFrom`. When two devices have it, `PadsReady` is `False` with
`PortAmbiguous`. `key` is a name that the pages know, and `j` and `]` get theirs now. The
digits can't be used.

With `spec.pads` and without `spec.live.notes`, the listener claims only the port of the
pads, which takes one cable. No note then shows on the page or lights it, and `LiveReady`
stays absent. Without `spec.pads`, nothing changes.

## Pads that also play

A pad sends a note, and the router takes it to the synthesizer. In Patch mode most
synthesizers play only one channel, so nobody hears it. With a drum part on channel 10,
"record" would also be a drum. Then the drum part gets another channel, and a `Sequencer`
plays it there, or the pads get a channel that nothing plays. The guide will say so, and how
to see which notes a pad sends.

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

A fake listener presses each pad on each page of `pagekeys_test.go`, and the result has to
be the one of the key. Other tests send an old note, a note of before the connection, the
same line twice, and a pad while a name is typed. On a real keyboard, we'll check the
numbers of the pads, record a layer from the pads alone, and hit pads next to each other
to see whether one also triggers its neighbor.
