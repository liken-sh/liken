# 105, MIDI instruments

Proposed on 2026-12-25. On the same day we built the ports, the
connections, the claims, and the silence, as
[`midi-operator`](../midi-operator/plans/00-design.md), which answers the
question about virtual cables. We also built
[`Synthesizer`](../midi-operator/plans/completed/01-synthesizers.md)
for the Roland JV-2080. The exclusive hold for a transfer, the studio's
instruments and the MIDI file of a recording aren't built.
[Plan 106](completed/106-hardware-labels.md) keeps `midi-operator` off
the machines that have no MIDI, and [`liken` milestone
115](../liken/plans/completed/115-a-sound-cards-midi-is-a-device-of-its-own.md)
gives it the devices to claim. A machine with instruments declares the
modules `snd_seq_midi` and `snd_virmidi`.

You'll be able to plug a USB keyboard into a `liken` machine, play a
synthesizer with it, and record the notes along with the sound. With the
notes saved, you can fix a wrong one or replay a take through a
different patch.

A new `midi-operator` will make the connections. It will work without
`audio-operator` or any studio software. Today `liken` publishes a MIDI
keyboard as a sound card with no audio, and nothing carries its notes
anywhere.

## The design

- **Notes stay in the kernel.** The ALSA sequencer, the kernel's MIDI
  router, will carry them. We expect a connection to keep working while
  the operator restarts. Notes never go through the Kubernetes API or
  MQTT.
- **`liken` will publish a card's MIDI apart from its audio**, as it
  splits a GPU. Today `audio-operator`'s claim takes the whole card. A
  card with only MIDI will no longer count as a sound card.
- **`MidiPort`** will be observed only, one for each direction of each
  device. The router announces ports that come and go, so nothing polls.
- **`MidiConnection`** will declare that one port feeds another. Each
  end will use a selector, as a `Mixer` does, so it survives a move to
  another USB port or machine. Both ends must be on one machine.
- **A pod will claim a port** and get a private virtual cable
  (`snd-virmidi`) that the operator connects in the router. Several pods
  can listen to one port. Only the operator will open the router,
  because the router shows every port to whoever opens it.
- **The operator will silence what a pod leaves behind.** When a pod
  dies with a note held, the router sends no note off, so the
  synthesizer keeps sounding. The operator will send "all notes off"
  when a claim ends.
- **A backup or a restore will have the synthesizer to itself.** The
  router merges senders event by event, so a note played during a long
  SysEx transfer lands inside it and breaks it. The operator will hold
  the other connections to that port until the transfer ends.
- **`Synthesizer`** will be to an instrument what `Receiver` is to an
  amplifier, with a driver block for each brand. Its status will report
  the identity, the mode, and the selected patches. The first driver
  will be `roland`, for the JV-2080.
- **Few controls.** Commands will select a patch or a Performance and
  back up the user memory. The operator will act once on each command
  and never undo a change made on the front panel.
- **`studio-operator`** will name an instrument, the ports it's played
  from, and the mixer channels its sound returns on.
- **`recording-operator`** will save a standard MIDI file beside the WAV
  files, with the notes and the front panel edits, on the same clock.

## What we measured

On 2026-12-25 we connected an Akai MPK mini 3 and an XR18 to a `liken`
machine by USB, and a JV-2080 to the XR18's MIDI IN and OUT with USB-DIN
Pass Thru on.

- Copying bytes from one raw MIDI device to the other played the
  JV-2080. The keys sent on channel 1 and the pads on channel 10.
- The JV-2080 answered a MIDI Identity Request, and data requests for
  its mode, its patch number, and its patch name.
- With its Tx Edit Data setting on, it reported patch changes and each
  step of a filter sweep. We received none of these before we set it. So
  the status needs no polling, but a sweep must not become a status
  write for each step.
- A second program that opened the XR18's raw MIDI output waited until
  the first one closed it. Raw devices can't share a port.
- `liken`'s image has the router and virtual cable modules. No machine
  loads them unless its `Machine` lists them.

## What we set aside

- **PipeWire for the routing.** It can carry MIDI, but the kernel
  already has a router, and a restart of PipeWire would drop the notes.
- **MIDI inside `audio-operator`.** A keyboard and a synthesizer are
  useful with no audio capture.
- **Enforcing the synthesizer's settings.** It would fight the person at
  the front panel.
- **Every sound parameter in the status.** There are thousands. A backup
  holds them.
- **For later:** a looper or sequencer, which would be an application
  that claims ports, and MIDI over a network or Bluetooth.

## Open questions

- Where does a backup go, and what restores it?
- Does Tx Edit Data stay on after the JV-2080 is switched off?

## How we'll prove it

1. **First, the virtual cable, on a laptop.** This ran on 2026-12-25,
   and the cable does what the design needs. A cable delivers nothing
   until its reader's first read, so a recorder must read once before
   the first note. We haven't compared the timestamps with recorded
   audio, so step 3 has to.
2. **Then on a machine with the instruments.** Restart the operator
   during a held chord and hear no change. Unplug the keyboard, plug it
   into another port, and play again.
3. **Then a recording.** Replay its MIDI file through the JV-2080 and
   compare it with the WAV files, including a filter sweep.
