# 26, A loop as long as somebody plays

Proposed and built on 2027-01-01.

`L` teaches the clock a chord loop ([plan 16](../16-a-chord-loop-learned-by-ear.md)). While the clock
runs, the loop begins with the next bar, which can be a moment away. Its length is the one of the
last loop, or 4 bars, and somebody with both hands on a guitar can't press a key for more.

So nobody counts somebody in any more, and nobody asks for a length. `L` listens. The first chord
begins bar 1, and two bars without a strum end the loop.

## What somebody sees and hears

1. **`L`, or pad 7, listens** for as long as it takes. When the clock stands, the click ticks at
   the tempo of the clock, and drums and bass wait. When it runs, the band goes on.
2. **The first chord is beat 1 of bar 1.** When the clock stood, it's the beat nearest to the
   strum. When the band plays, it's the nearest bar line, so that the patterns of the drums keep
   their place. A single note begins nothing.
3. **The page shows each bar** as it fills. The bass rests.
4. **Two bars without a new strum end it,** and aren't in the loop. A chord that rings on is no
   strum. One empty bar in the middle stays. `L` ends it at once, with the bar that plays, or the
   one before in the first half beat. After 32 bars it ends by itself.
5. **One strum of the first chord at the end is a landing** and no bar of the loop, when the loop
   without it has 4, 8, 12, or 16 bars.
6. **The loop then begins at its first bar,** with the next bar line, and with drums and bass.
7. **`esc` gives up.** The old loop stays until the new one is complete.

## A count-in without an end

Everybody who follows the clock knows a count-in: the click ticks, and drums and bass wait. So the
clock that waits for somebody is one whose count-in has no end yet. No `Sequencer` changes.

In such a count-in each beat is a bar of its own, with the number 0. So no beat sounds like the
first one before somebody says which one it is, and bar 1 can begin at any beat.

### `spec.clock.loop.listen`

```yaml
loop:
  listen: { startAt: "2027-01-01T14:00:00Z", enterAt: 42 }
```

- **`startAt`** is the `startAt` of the clock at that start, letter for letter. That start has a
  count-in without an end. For any other start the field says nothing.
- **`enterAt`** is the beat with which bar 1 begins, counted from 1 at the first beat of the
  count-in. Without it, the count-in goes on. `bars` has the loop by then.

`control` writes both. It takes `listen` away when bar 1 plays.

### Between `follow-clock` and the conductor

- `start` has `"listen": true` for such a start.
- `{"do": "enter", "run": "...", "beat": 42}` says where bar 1 begins. When that beat is over, or
  too near for the chords of bar 1 to go out a beat before it, bar 1 begins a whole number of bars
  later, by the meter that somebody asked for. A second `enter` for a run that has entered does
  nothing. An `enter` for another run is refused.
- The state has `"listening": {"beat": 17}` while the count-in has no end, at the first tick of each beat. `bar.number`
  is 0. A `stop` ends such a clock with the beat. Tempo and meter change as usual.
- After an hour of it, the clock stops with the reason `NobodyPlayed`.
- In `changes[]`, an entry from such a count-in has `"listening": true`. Its beats aren't bars of
  a song, so `status.tempo` leaves it out.

When the band plays already, the conductor has nothing new to learn. `learn` says that the loop
isn't known while somebody plays it, as today, and at the end `begins` has the bar at which it starts.

## Strums

The chord finder's crate finds strikes already, for the time at which a chord began. On recorded
guitars, that misses most of a damped rhythm, and hears a strike each half second in a chord that
rings on. So a second detector (`chord-ear/src/ear/attacks.rs`) looks at how fast the high notes get
louder. Each input in
`GET /state` gets `"strikes": [...]`: the moments of the last 10 seconds at which somebody struck
the strings, in the same time as the other fields, the oldest first. A line comes soon after each
strike. For an input with a MIDI keyboard, `control` takes the keys.

## How we'll prove it

Tests for each part, recorded guitars for the strikes, and an evening in a studio with a
synthesizer and the real clock.
