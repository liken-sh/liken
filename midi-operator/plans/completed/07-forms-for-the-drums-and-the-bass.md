# 07, Forms for the drums and the bass

Proposed on 2027-01-01. Steps 1, 2, and 3 of "The order" were built on the same day. The key `\` is
part of [plan
27](../../../recording-operator/plans/completed/27-a-picture-of-the-pads-and-a-key-for-the-form.md) of
`recording-operator`. Steps 4 and 5 moved to [plan
08](../08-drums-that-hear-the-bass-and-forms-from-a-configmap.md). The format of the files got two
things that this plan doesn't have: `part walk for punk-rock`, which gives some patterns a part of
their own, and the step `next-root` of the bass. This plan takes over step 5 of [root plan
110](../../../plans/110-a-chord-loop-that-every-sequencer-follows.md), the drums that react to a
loop, and the fills and crashes in [plan 04](04-a-clock-that-says-the-chords.md).

On a real machine, with the outputs muted, the two programs played 36 bars each of `signpost`,
`hold-the-one`, and `trading` at 180 beats per minute. Every turn came in its bar, and no beat 1 was
missing. The bass had the form `trading` twice, and left out the end of bar 8 only when the drums
played a fill there. When the pod of one program was deleted, the pod of the other stayed, and
both were `Ready` again after a few seconds. Two `Sequencer`s that name each other haven't run on a
real machine, and nobody has played to the forms on an instrument yet.

Somebody teaches the band a chord loop and improvises over it. The drums and the bass then play the
same four bars until the person stops. Real players keep the groove and mark the time in larger
circles: something small every 4 or 8 bars, a change after 16, and something big after 32. The
person who improvises hears where they are, and feels the big moment come.

We'll add **forms**. A form says what a program does in these larger circles, and a pattern stays
what it is now, the groove. Any form can go with any pattern in its meter. Five recordings, made
with a prototype outside the tree, had drums and bass on three forms. The maintainer heard them and
chose this direction. Nobody has played to them yet.

## What a person sees

- **A `Sequencer` has `spec.form`,** the name of a form from `status.forms`. A change is heard from
  the next bar on, as with `spec.pattern`.
- **A form is on by default.** Without `spec.form`, the program plays the form that is the default
  for the style of its pattern. `status.form` always names the one that plays.
- **`plain` is a form with nothing in it.** There's no switch to turn forms off. With `plain`, a
  program plays the bytes that it played before this plan, and a test compares them.
- **On the recorder's screen, `\` goes to the next form,** and with shift to the one before. The key
  is beside `[` and `]`, which change the pattern. It takes along every `Sequencer` whose
  `status.form` is the same, by the rules of the brackets. When the next form is the default for the
  style, the key removes `spec.form` and doesn't write the name. So after a way around the list, a
  change of style changes the form again. The row of a `Sequencer` shows the form beside the
  pattern.
- **`\` can be on a pad** through `spec.pads.keys`. Which pad has it by default is part of the work on
  the pads in `recording-operator`.
- **A name that isn't in the list** is `FormNotFound` in `Ready`, as `PatternNotFound` is for a pattern.
  The program plays the default.

## The first forms

| Form | Default for | What happens |
| --- | --- | --- |
| `plain` | every style without another one | The pattern, and nothing else |
| `signpost` | `rock` | A short fill, a long one, the short one again, and a big one with a crash after it. The ride takes the place of the hi-hat in the second half. The bass walks into each new section |
| `hold-the-one` | `funk` | No fills. At each turn, something is left out or moves, and the bass gets a run. A break comes at the end, and then a hard beat 1 |
| `trading` | `soul` | The drums and the bass take turns with small licks, two fills alternate, and both play the big bar |
| `breath` | none yet | A turn is a wait. At the end, everybody stops on beat 3 and lets it ring |

`breath` is a second choice for soul. It may become the default for `ballad` after somebody has played with it.
Blues, jazz, country, ballads, and Latin keep `plain` for now, and their own forms need another plan.

## The file

Each program has its own forms, one text file for each, in `drums/forms/` and `bass/forms/`. The
name has the number, as in `002-signpost.txt`. Two programs that play together have a form with
the same name, and each file also works alone. This is a part of one for the drums:

```
# Two fills take turns. The ride comes after 16 bars, and the big bar after 32.
default for soul

each 4 bars:  play lift, 1st of 2        # the bass takes the 2nd
each 8 bars:  play fill-a, fill-b in turn, from either
each 16 bars: change time to ride, then crash 8
each 32 bars: play big, then crash 9
strength 6
ghosts 80%

part lift from beat 4
hat   .... .... .... 5.5.
snare .... .... .... 7.57
kick  .... .... .... ..7.
```

The lines at the top:

| Line | Meaning |
| --- | --- |
| `default for soul` | The styles that have this form by default. No style is in two forms of a program |
| `meter 3/4` | The meter of the form. Without it, 4/4. With a pattern in another meter, the program plays `plain`, and `Ready` and `status.form` say so |
| `each 8 bars: play …` | What the last bar of the circle has. **Of the lines with `play`, only the longest circle that ends in a bar counts** |
| `each 16 bars: change …` | What all bars after it have. The next time takes it back. A `change` always counts, also when another circle plays something in that bar |
| `strength 6` | How much softer or louder a note can be, from 0 to 20 of MIDI's 127 |
| `ghosts 80%` | How many of the notes of strength 1 to 3 are played |

What `play` can have:

- **`one of a, b`** leaves the choice to chance, and **`a, b in turn`** goes through them. `from
  either` lets chance say which one is first.
- **`1st of 2`** plays it every second time, and leaves the other time to a partner. This and
  `in turn` count only the times when no longer circle had something to play, and begin again
  with each longest circle. So a program that starts late agrees with the others.
- **`then crash 8`** adds a note on the next beat 1, and **`then hard`** plays that beat harder. Both
  happen only after a bar that this program played itself. So no crash comes in the first bar.

What `change` can have: another drum for the one that keeps the time (`time to ride`), another
pattern (`pattern to four-on-the-snare`), one bar of each 4 (`bar 2 of 4 to answer`), a part on top of
the pattern (`add push`), or no ghost notes (`ghosts to none`).

A part has the notation of a pattern, and the swing and the `late` lines of the pattern that plays:

- **`from beat 4`**, or `from beat 4.5`, says where it begins. From there on, it takes the place of the
  pattern. Without it, it's the whole bar.
- **`only snare`** replaces that drum, and the others play on.
- **A part is played as it's written.** No `change` reaches into it.

**An error names the file, the line, and what would be right,** and fails the build of the image.

`drums show signpost --loop 12` prints one letter for each bar, so a person can see a form without
working out the rules. The tests compare these pictures for loops of 1 to 32 bars.

## How long a circle is

The chord loop comes first, so the last turn is always at its end:

- **When the loop is at least twice as long as the circle,** the circles are counted back from
  the end of the loop. The bars that are left over make the first one longer.
- **Otherwise the circle is the loop,** doubled until it's at least that long.

The turns come after these bars, until the longest circle ends:

| Loop | 4 | 8 | 16 | 32 |
| --- | --- | --- | --- | --- |
| 1, 2, 4, or 8 bars | 4, 8, 12 … | 8, 16, 24, 32 | 16, 32 | 32 |
| 12 bars | 4, 8, 12 … | 12, 24, 36, 48 | 24, 48 | 48 |
| 5 bars | 5, 10, 15 … | 10, 20, 30, 40 | 20, 40 | 40 |
| 10 bars | 6, 10, 16, 20 … | 10, 20, 30, 40 | 20, 40 | 40 |

A script compared all loops from 1 to 32 bars. A bar that ends a longer circle always ends the shorter ones
too. Each turn is in bar 4 of the pattern, because `pattern_bar` counts back from the
end as well. The longest circle is 1, 2, 4, 8, 16, or 32 rounds, so nothing moves when the round in
the message of plan 04 goes from 127 to 0. The programs need no new message, and one that starts
late is in the right place.

- **Without a loop, the program counts from bar 1.** When somebody turns the loop off, it goes on with
  the number of the bar, which can be anywhere in a circle.
- **In the first round of a loop that somebody teaches,** the program plays `plain`, so that nobody
  takes a fill for the end of the loop. Until the first chord, nothing on the clock says that somebody
  wants to teach one, and the form goes on.

## What a pattern says about itself

Not every pattern can take every form. These lines are new in the text of a pattern, and a pattern
without them plays as it does today:

- **`fill 4, else 2`** says that bar 4 is a fill, and that bar 2 plays in its place under any
  form but `plain`. Otherwise a fill would come every 4 bars. These have it: `four-on-the-floor`,
  `big-chorus`, `punk-rock`, `linear-funk`, `cowbell-funk`, and `four-on-the-snare`.
- **`form plain`** makes `plain` the default for this pattern. `rock-fill`, `funk-fill`, and `soul-fill`
  have it, because they are only fills. So do `big-chorus`, `second-line`, `linear-funk`, and
  `slow-jam` until somebody has heard them with a form. The list of patterns carries it, so
  that `status.form` is right.
- **`time ride`** names the drum that keeps the time, when it isn't the `hat`. `half-time` and
  `boogaloo` have the ride already, `tom-groove` the floor tom, and `cowbell-funk` the cowbell. Where the
  time has the sound that a form changes to, it changes to the `hat`.

**The drums have to read these texts while they run.** Today the build makes a MIDI file of each
one, and the swing and the `late` lines are then part of the notes. The image will have the texts, as
that of the bass has. Somebody's own MIDI file still plays. Under a form, its parts are
straight.

## What chance decides

Chance picks between the parts after `one of`, leaves out some ghost notes, and makes each note a
little softer or louder, by at most `strength`. A pick stays for the whole of the longest circle,
so a person can recognize it when it comes back. **Chance never decides where something happens, and it never
moves a note in time.** The tests give the program its random numbers.

## How the players hear each other

Each program is on its own. The drums don't know that there's a bass, and no message says "fill
now". They share only what musicians in a room share: the beat, the chords, and the notes that they
hear. `spec.hears` has a cable for that already, and the bass will know the entry `drums`, and the
drums the entry `bass`.

- **Counting says when, and hearing says how.** Both files put the big bar at the same place, so it
  works with one player too.
- **Who hears something only leaves notes out of the plain groove, or plays the next beat 1
  harder.** It never adds a note.
- **A part of a player's own form always plays whole.** In the prototype, the bass heard the drums
  begin the big bar, made room for them, and lost its own half of it.
- **The bass takes two loud new notes within a beat for a fill,** in the last bar of 4. New means
  that the last 8 bars without a fill had nothing at that place.
- **The drums take a run of the bass for its turn,** and leave their lift out.

- **The program needs more than one thing to listen to.** The bass has the keyboard and the drums, and
  `clock` takes only one input beside the clock today. It will take one for each name, and say which
  one a note is from. Ticks on such an input count for nothing.

### What has to change in the operator

**1. An entry of `hears` that finds no port no longer keeps a program from starting.** Today two
`Sequencer`s that name each other both wait with `NoMatch` forever, and a partner that is gone keeps the
other from starting. That's also so for `SeveralMatches`, `InvalidSelector`,
`DifferentMachines`, and `NodeNotReady`.

- A new condition, `Hearing`, has these reasons and names the entry. It's `True` when each entry has a
  port, and it isn't there without `hears`. `Ready` is about the clock and the instrument alone.
  A muted partner changes nothing in `Hearing`.
- **The claim asks for the source of the clock once more, under the name of the entry.** The device is
  always there, and each request has a cable of its own already. The node connects the cable
  to the port in `status.hears`, also when that changes later. So no pod is replaced while
  somebody plays.
- **The hold of the claim gets the port that is connected now.** A release before this one reads it
  there, so after a rollback it connects the right port and not the clock.
- **No upgrade and no rollback replaces a program that runs,** as `AGENTS.md` asks. The version of a
  claim has the ports in it today. When only they differ, the matcher writes the new version on the
  claim and keeps the claim, for which it needs the verb `patch`. Tests take a claim of the last
  release through an upgrade, and one of this release back.

**2. A muted `Sequencer` is silent for the ones that hear it too.** Otherwise the bass would make
room for a fill that nobody hears. A recorder that claims the port still gets the notes.

**3. A form goes to the program as a Control Change,** number 3, which MIDI leaves undefined, on the
program's channel and on the cable of its clock. The value is the number of the form, and 0 is the
default for the style. It's a message of its own beside the Program Change, and goes out without
`spec.pattern` too. Only an image that lists `forms` gets it.

**4. `/sequencer.yaml` has a second list, `forms`.** An entry has `name`, `number` from 1 to 127, `beats` and
`unit`, and `defaultFor`. In `patterns`, an entry can have `form`. The manual will say that the
pattern with the lowest program plays when `spec.pattern` is empty, because `status.form` depends on it. The
way from the image to the operator keeps the form of today's list, so that a release before this
one still reads the patterns after a rollback.

Each entry of `hears` takes a cable, so drums and a bass that hear each other need two more than
today. The guide has to say so.

## The order

Each step is useful without the next, and can be released alone:

1. **The operator:** the four changes above.
2. **The drums with their forms,** and `\` on the recorder's screen.
3. **The bass with its forms,** which hears the keyboard and the drums.
4. **The drums hear the bass.** This comes last, because two players that react to each other are
   harder to judge than one.
5. **Forms from a `ConfigMap`,** so that a person can change a file and hear it a few bars
   later, without a new image.

## How we'll know

- The bytes of `plain` are those of the release before, for every pattern, with and without a loop.
- The pictures of each form, for every length of loop.
- Each form with every pattern of its style in 4/4. Somebody listens to recordings of these before a
  release, because a test can't hear a fill that doesn't belong.
- The drums and the bass play to each other in one test, with a fake clock and no cable between them
  but the notes: a fill, a mute, a partner that leaves, and one that comes back.
- On a real machine: two `Sequencer`s that name each other both start, in either order, and the pod
  of one stays when the other is deleted.
- **A person plays to each form for several minutes.** They should feel the big bar coming in the
  second time around. If they don't, its mark has to be stronger, or the circle shorter.

## What we set aside

- **A form as one more pattern,** such as `soul-in-turns`. It needs no new field, but every groove
  would need a copy for each form.
- **A map with one letter for each bar as the file.** It's easy to see, but each length of loop needs
  a map of its own. The `show` command prints that map.
- **A kind of its own for forms.** The programs have no token to read it, and it would be YAML around
  the same text.
- **A message that tells everybody what to play now.** Then one program leads, and the others can't
  play without it.
- **Listening to the guitar.** The chord finder hears each strum, and could pass it on as notes. That
  needs a plan of its own.

## Open

- **Is the break in `hold-the-one` fun, or does it take the floor away from somebody who
  improvises?**
- **Is a turn every 8 bars too often** beside a slow song?
