---
name: follow-a-chord-loop
description: "Write a sequencer that knows the chord of now and the next one, from the message about a chord loop on a MidiClock: read the message with a complete example in Python, find the chord at a tick, take corrections, and begin a pattern with the loop. Use when a Sequencer of your own should play a bass line, an arpeggio, or a pad to chords that go around, or when its pattern should begin where the chords do."
---

This skill is the guide at https://liken.sh/midi/docs/guides/follow-a-chord-loop/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Follow a chord loop

A clock can say the chords of a song that goes around, such as `Am F C G`. It says each bar
before it begins, so a bass can lead to the next chord, and a drum pattern can begin with
the loop. [`recording-operator`](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#give-the-clock-a-chord-loop)
sends such a clock.

This guide adds the chords to a program that follows the clock already.
[Write a sequencer](https://liken.sh/midi/docs/guides/write-a-sequencer/) has the steps before it. A program that
ignores the message plays as it did before.

## Read the message

The clock has one more message, of 24 bytes.
[Clock messages](https://liken.sh/midi/docs/reference/clock-messages/#the-chords-of-a-loop) says what each byte
means. This Python program prints the chord at each beat. It needs no library:

```python
import os

TICK, START, STOP = 0xF8, 0xFA, 0xFC
NOTES = "C Db D Eb E F F# G Ab A Bb B".split()


def read_messages(device):
    """Yields each tick, Start, and Stop, and each SysEx message as bytes."""
    sysex = bytearray()
    while chunk := os.read(device, 256):
        for byte in chunk:
            if byte >= 0xF8:  # These can come between the bytes of another message.
                yield byte
            elif byte == 0xF0:
                sysex = bytearray([byte])
            elif sysex:
                sysex.append(byte)
                if byte == 0xF7:
                    yield bytes(sysex)
                if byte >= 0x80:
                    sysex = bytearray()


def read_loop(message):
    """Returns the number of the bar, and its place and its chords, or None."""
    if len(message) != 24 or message[:5] != b"\xf0\x7dlk\x01":
        return None
    low, high, place, length, turn, taught = message[5:11]
    chords = [tuple(message[at : at + 6]) for at in (11, 17) if message[at]]
    return low + 128 * high, (place, length, turn, taught, chords)


def follow(messages):
    """Yields the bar, the beat, and the chord at each beat of the clock."""
    loop, bar, next_bar, tick, ticks_in_beat = {}, None, None, 0, 24
    for message in messages:
        if message == STOP:
            loop, bar, next_bar = {}, None, None
        elif message == TICK:
            if next_bar is not None:
                bar, next_bar, tick = next_bar, None, 0
            if bar is not None and bar > 0 and tick % ticks_in_beat == 0:
                beat = tick // ticks_in_beat + 1
                chords = loop[bar][4] if bar in loop else []
                begun = [chord for chord in chords if chord[0] <= beat]
                yield bar, beat, begun[-1] if begun else None
            tick += 1
        elif message == START:
            pass
        elif message[:5] == b"\xf0\x7f\x7f\x03\x02":  # Time Signature
            ticks_in_beat = 96 >> message[7]
        elif message[:5] == b"\xf0\x7f\x7f\x03\x01":  # Bar Marker
            number = message[5] + 128 * message[6]
            next_bar = number - 16384 if number >= 8192 else number
        elif said := read_loop(message):
            number, bar_of_loop = said
            loop = {key: value for key, value in loop.items() if key > number - 4}
            loop[number] = bar_of_loop


if __name__ == "__main__":
    clock = os.open(os.environ["MIDI_DEVICE_CLOCK"], os.O_RDONLY)
    for bar, beat, chord in follow(read_messages(clock)):
        if chord is None:
            print(bar, beat, "no chord")
            continue
        _, root, bass, third, fifth, seventh = chord
        notes = [NOTES[(root + above) % 12] for above in (0, third, fifth, seventh)]
        print(bar, beat, "bass", NOTES[bass], "notes", *dict.fromkeys(notes))
```

For `Am` and then `F`, it prints:

```
1 1 bass A notes A C E
1 2 bass A notes A C E
1 3 bass A notes A C E
1 4 bass A notes A C E
2 1 bass F notes F A C
```

The example ends when the clock's device does. Your program also has to end its notes when no
tick comes any more, as
[the reference](https://liken.sh/midi/docs/reference/clock-messages/#for-a-follower) says.

## Take the chord of now

- **Look the chord up at each tick, not only at the beginning of the bar.** Somebody can
  change the loop while it plays. The clock then says the bar again, also the one that
  plays, and the newest message about a bar counts.
- **Play a third of 0 as a chord without a third.** Nobody knows whether `A5` is major or
  minor, so a note 3 or 4 half steps above the root can be wrong.
- **Take `bass` for the lowest note.** In `C/E` the root is C, and the bass plays E.
- **Rest where there is no chord.** A bar without a chord is a bar that somebody hasn't
  played yet, when byte 11 is 1. A bar without a message, or with a length of 0, is in no
  loop. A program that also [hears a keyboard](https://liken.sh/midi/docs/guides/run-a-sequencer/#let-it-hear-a-keyboard)
  can follow that then.

## Lead to the next chord

The clock says a bar one beat before it begins. So on the last beat, the entry `bar + 1`
is there, and its first chord is where a bass line goes. For the second chord of a bar, look at
the bar itself.

Have something to play when the entry isn't there. The first bar after the count-in is known
on the count-in's last beat, but a program that starts late hears nothing about its first bar,
and a clock without a loop never says one.

## Begin a pattern with the loop

A pattern of 4 bars often has its fill in the last one. When a loop has 6 bars, the fill
belongs in the bar 6, and not in the bar 4. The patterns of the
[drums](https://github.com/liken-sh/liken/blob/main/midi-operator/drums/README.md) keep
these rules. Keep them too, and your part has its end where the drums have theirs:

- The last bar of the loop plays the last bar of the pattern, and you count back from there.
  When a loop of 5 bars has a pattern of 4 bars, its bars play 1, 1, 2, 3, 4.
- A loop that is shorter than the pattern goes around until it is as long as the pattern
  or longer, and that counts as one loop. Go around 1, 2, 4, 8, or 16 times, because the
  number of rounds in the message goes back to 0 after 127.

```python
def bar_of_pattern(place, length, turn, bars):
    """Returns which bar of a pattern plays, from 1."""
    rounds = 1
    while rounds * length < bars and rounds < 128:
        rounds *= 2
    bar, whole = turn % rounds * length + place - 1, rounds * length
    begin = whole % bars
    return (bar - begin if bar >= begin else bar) % bars + 1
```

## Test it without a clock

[`loop-messages.jsonl`](https://github.com/liken-sh/liken/blob/main/midi-operator/clock/testdata/loop-messages.jsonl)
has examples of the message with what each one means. The tests of `midi-operator` and of the
program that sends the clock use the same list.
