# 02, Backing tracks

Proposed and built on 2026-12-27.

People play along to a song from a phone, a computer, or a tab player. It
arrives on two channels of the mixer, and a `Studio` knows them only by name.
So no program can tell the song from somebody who plays. The tuner of
`recording-operator` shows the notes of the song as if they were a player's,
and nothing can process the song, because nothing knows which channels have it.

## The design

```yaml
spec:
  backingTracks:
    - name: phone
      channels: [phone-left, phone-right]
      returns: { mixer: xr18, channels: [15, 16] }
```

- **`channels`** has one or two channels of the `Studio`, by name, with the
  left one first.
- **`returns`** is optional. It has the channels of an interface's playback
  side on which a program can send the song back. A USB mixer has as many
  channels in that direction as in the other, so this needs no cable. They are
  numbers and not names, because nothing is plugged in there. The channels of a
  track with returns have to be on the same interface as the returns, because a
  program takes the song from the card that it sends it back to.

`status.backingTracks` gives the source and number of each channel, and for the
returns, the `Sink`, its node, and the class and selector for a consumer's
claim. The operator finds the `Sink` as the one on the same card as the
`Mixer`'s `Source`. If it doesn't find exactly one, it says so and guesses
nothing.

The condition `BackingTracksReady` is separate from `Ready`, as
`InstrumentsReady` is. A missing return must not stop a recording.

## What the mixer says about it

Two settings on the mixer decide what a player hears, and a person makes both.
The operator still changes nothing.

- **The return's channel has to take its sound from USB.** Each channel of an X
  Air mixer has a switch between its jack and a USB channel
  (`/ch/NN/preamp/rtnsw`), and a number for which one (`/ch/NN/config/rtnsrc`).
  The driver will read both, and the condition will name a channel that still
  listens to its jack.
- **The song's own channels should be muted.** Otherwise the song is heard
  twice, some seconds apart. A mute also tells the two ways to play apart:
  muted for play-along, and open for the plain song when the computer is off.
  The driver reads the mute of the inputs 1 to 16 today. It will read the one
  of the aux input too (`/rtn/aux/mix/on`).

The addresses are from the community wiki that `behringer/protocol.go` cites.
An XR18 answered all of these queries on 2026-12-27.

## What we set aside

- **A kind for every channel,** such as `guitar` or `drums`. The names say that
  to a person already. A field belongs here when a program acts on it.
- **A stereo output of the computer, with cables to two inputs.** It takes two
  preamps and converts the sound twice more.
- **The song's return on the song's own channels.** The aux input can switch to
  USB too, and one fader would do. But then the phone is silent whenever the
  computer is off.

## How we'll prove it

The fake mixer answers the new queries, and still fails a test on every packet
that would change a setting. `apiservertest` covers a backing track with and
without a return, a `Sink` that leaves, and two that match. On an XR18, play a
tone to the returns and see it on the meters of these channels. Then mute the
aux input, and check that the sound still arrives over USB.
