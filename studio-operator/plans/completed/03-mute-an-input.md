# 03, Mute an input

Proposed and built on 2026-12-28. A fake mixer proved it. No real mixer has been muted
with it yet, and no API server has evaluated the admission policy.

The studio's screen gets a key that mutes an input
([`recording-operator` plan 09](../../../recording-operator/plans/completed/09-a-song-in-layers.md)).
People hear their inputs through the mixer, so only the mixer can mute one. Until
now, no driver changes a setting of a mixer. This plan allows one exception, and
only this one.

## The design

### A command

```yaml
kind: Mixer
status:
  commands:
    mute:
      "9": { id: 7f0c…, at: 2026-12-28T20:14:03Z, muted: true }
  results:
    mute:
      "9": { id: 7f0c…, result: Confirmed }
```

A mute is a command and not a setting in the spec, as with the volume of a
`Receiver` in `equipment-operator`. Somebody can press the button on the mixer at
any time. With a wish in the spec, the operator would press it back.

- The key is the number of an input, and `aux` stands for the stereo input. It is a
  map, so that the three microphones of a drum kit, or two quick presses, don't
  replace each other.
- The operator sends a command once, and only when it is less than five seconds
  old, as in `equipment-operator` plan 23. It never sends one that it finds after
  its own restart.
- `Confirmed` means that the mixer reported the new state. The driver already
  subscribes to the mutes, so `status.inputs[].muted` changes by itself.
- When the mixer doesn't answer, the result is `Failed`, and nothing is sent
  later. A mute that comes a minute after the key would surprise somebody.

### The rule in the code

`mixer.Driver` gets one method that mutes an input. In `behringer/`, the encoder
still takes no argument. One function builds the two mute messages, and nothing
else can. The fake mixer allows exactly these addresses, with 0 and 1, and still
fails a test for any other message with an argument.

### A backing track without an input

`channels` of a backing track becomes optional. A backing track with only
`returns` is for a program that plays, such as the player of the layers. One of the
two has to be there.

### Who may send one

RBAC can only allow a whole status, and `status.source` decides what a session
records. So a screen gets a role with the names of its `Studio`'s mixers, and an
admission policy lets it change nothing but `status.commands`.

The operator's own writes of the status keep the commands and the results. No log
line and no `Event` says which input was muted, because the keys can come from
somebody who types a password.

## What we set aside

- **`spec.inputs[].muted`.** See above.
- **The screen's own message to the mixer.** It would be faster, but `kubectl`
  couldn't do it, and two programs would hold a connection that can write.
- **Solo, faders, gain and routing.** Each of them can change what a session
  saves or what an audience hears, and nobody has asked for one.

## How we'll prove it

Tests send each command to the fake mixer, press the button there at the same
time, and stop the mixer from answering. On a real mixer, mute and unmute each
input that is in use while a session records, and compare its track with the
sound before the mute.
