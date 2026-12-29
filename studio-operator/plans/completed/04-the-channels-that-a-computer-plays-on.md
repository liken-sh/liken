# 04, The channels that a computer plays on

Proposed and built on 2026-12-28. A fake mixer proved it. It has not run with a real mixer yet.

## The problem

A mixer with USB playback has channels that carry whatever the computer plays: a song without its vocals, the layers of a recording, a click. A `Studio` can only name them inside a backing track, as `backingTracks[].returns`. So a program that has nothing to do with the phone has to say that it plays on `phone`, or the `Studio` needs a backing track that no song arrives on. A person who reads the spec can't see that both programs share one pair of channels.

`BackingTracksReady` also misses the most likely reason for silence. It says when an input of the mixer doesn't take its sound from USB, and not when that input is muted.

## The design

`spec.playback` names the channels:

```yaml
playback:
  - name: computer
    mixer: desk
    channels: [15, 16]
    class: audio-return
backingTracks:
  - name: phone
    channels: [phone-left, phone-right]
    playback: computer
```

- An entry of `playback` has the fields that `returns` had, and a name. `class` keeps its default.
- `backingTracks[].playback` is the name of an entry. It is optional, because a `Studio` can name a backing track only to keep it out of the tuner. `backingTracks[].returns` goes away, and `channels` is required, because a track that only a program plays was a workaround for the missing name.
- The API server refuses a name that isn't in `playback`, and an entry with another number of channels than the track.
- `status.playback[]` has the `Sink`, the node, the class, the selector, and the channels of each entry, as `status.backingTracks[].returns` had them.
- The condition `PlaybackReady` says whether each `Sink` was found. `BackingTracksReady` is about the channels of the tracks, and whether they are on the `Mixer` of their `playback`.
- `PlaybackReady` stays `True` and warns when nobody can hear an entry: no input of the mixer takes the USB channel, or the input that takes it is muted. A person makes these settings and can want them.
- The warning that a song is heard twice goes away. What plays the song decides by the mute of the phone whether to play it, as `recording-operator` plan 10 describes.

The kinds are `v1alpha1`, so the old field goes away with no conversion. The API server ignores `returns` in a `Studio` that is stored already, and the track then has no `playback`, which the condition of the program says.

## What was set aside

- **Keep `returns`, and let several things refer to a backing track.** That is what exists. The name of the phone then stands for the computer.
- **A `playback` on the `Mixer`.** The mixer has 18 playback channels, and which of them are free is a fact of the room, as the names of the inputs are.

## The proof

Unit tests of the CRD's rules and of both conditions, with the simulated mixer for the mute. On a real mixer: mute the input that takes the playback channel, and read the warning.
