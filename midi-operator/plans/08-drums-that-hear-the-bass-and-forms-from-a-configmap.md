# 08, Drums that hear the bass, and forms from a ConfigMap

Proposed on 2027-01-01. Nothing is built. These are steps 4 and 5 of [plan
07](completed/07-forms-for-the-drums-and-the-bass.md), which has the design of both. The first
three steps are built, so the bass hears the drums, but the drums don't hear the bass.

## Drums that hear the bass

The drums will know the entry `bass` in `spec.hears`, by the rules in "How the players hear each
other" of plan 07. They take a run of the bass for its turn and leave their lift out. They only
leave notes out of the plain groove, or play the next beat 1 harder.

The program of the drums takes only the clock today. It will take one more input for each entry, as the
bass does. It uses one more cable of the machine, and the guide has to say so.

We'll do this after somebody has played with a bass that hears the drums. Two players that react
to each other are harder to judge than one, and a fault in one could hide in the other.

## Forms from a ConfigMap

The forms are files in the image of each program. Somebody who wants another fill has to build an
image. A `Sequencer` will take forms from a `ConfigMap`, and the program will play a changed file
a few bars later, without a new pod.

Three things are open:

- **Who reads the files first.** The operator has to list the forms in `status.forms` before a
  person can select one, and only the program knows the format.
- **Where a person sees an error in a file.** In the image, an error fails the build. Here, the
  form that plays has to go on, and a condition has to name the file and the line.
- **Whether a file with the name of a form in the image takes its place.**

## How we'll know

- The drums and the bass play to each other in one test, with a fake clock and no cable between them
  but the notes: a run, a mute, a partner that leaves, and one that comes back.
- On a real machine, two `Sequencer`s that name each other both start, in either order.
- A changed file is heard without a new pod, and a file with an error changes nothing that
  plays.
