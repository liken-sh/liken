# Milestone 115, A sound card's MIDI is a device of its own

Proposed and built on 2026-12-25. Tests prove the design against a fake
sysfs with the layout of a real mixer and a real keyboard. On the same
day a real machine published the router and the virtual cables, and a pod
that claimed both passed a note from one cable to another. The pod had no
PCM node, and `audio-operator` didn't claim the cables. On another
machine, a real USB mixer became an audio device and a MIDI device, and a
real keyboard became a MIDI device alone. The audio pod there held the
keyboard until it was replaced.

A USB keyboard and the MIDI jacks of an audio interface are sound cards
to the kernel, so `liken` publishes them as sound cards.
`audio-operator` claims every sound card, so it takes a keyboard that
has no audio, and nothing else can use an interface's MIDI jacks. The
kernel's MIDI router isn't published at all, because it belongs to no
card. Root plan 105, MIDI instruments, needs all three.

## The design

- **A card with audio and MIDI is two devices**, as a GPU is a render
  node and a card node. The audio keeps the card's name, so a claim that
  was allocated before the upgrade still resolves. The MIDI has the
  suffix `-midi`.
- **A card with only MIDI is one device**, under the card's own name. It
  no longer has `sound.liken.sh/supportsSound`, so `audio-operator`
  leaves it alone. A claim that `audio-operator` was allocated before the
  upgrade still gets the keyboard, so its pod keeps working, and the
  keyboard is free once that pod is replaced.
- **`supportsSound` needs a PCM node.** A sound server plays and records
  through PCM nodes, so a card with only controls doesn't have the
  attribute either.
- **`midi.liken.sh/supportsMidi: true`** marks each MIDI device. The
  domain isn't the driver's, for the reason that `supportsSound` isn't:
  another driver can publish MIDI too.
- **A MIDI device has the card's MIDI nodes and its control node.** The
  MIDI nodes are `midiC*`, `umpC*` for MIDI 2.0, and the older OSS names
  for the same ports, such as `/dev/midi1`, which `liken`'s kernel also
  registers. On a card with audio, everything else stays with the audio:
  the hwdep nodes, which reach a codec, a mixer, or a DSP, and the jack
  sensors. alsa-lib opens the control node before it opens a raw MIDI
  node, so a program such as `amidi` fails without it. The audio device
  has the control node too.
- **The router is a device named `sound-seq`**, with the node
  `/dev/snd/seq` and `midi.liken.sh/router: true`. It is published only
  when `spec.modules` loads `snd_seq`, or a module that needs it such as
  `snd_seq_midi` or `snd_virmidi`. It is exclusive, because a program
  that opens it can read and connect every MIDI port of the machine. It
  doesn't have `/dev/snd/timer`, because the kernel opens the timer of a
  sequencer queue itself.
- **The virtual cables of `snd_virmidi` need no rule of their own.** The
  kernel makes them as a card with only MIDI, so `midi-operator` claims
  that card as it claims a keyboard. The card is a platform device, so
  its name, `platform-snd-virmidi-0`, doesn't depend on the order in
  which the cards load.
- **`liken.sh/midi`** is `present` when the machine publishes the
  router, and `absent` otherwise, under the rules of root plan 106. A
  keyboard doesn't have to be plugged in, so `midi-operator` is already
  running when one is.

## What we set aside

- **Loading the router when a pod claims it.** A machine loads only the
  modules that its manifest names, and this is no reason to change that.
- **A device for each virtual cable.** `midi-operator` hands those out.
