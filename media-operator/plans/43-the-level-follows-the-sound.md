# 43, The level follows the sound

Proposed on 2026-10-04. Not built. A volume press would set the level
on the device that plays the unit's sound. At the time, it set the
level on the `Receiver` whenever the unit's screen was wired through
one, even when the sound played somewhere else.

On 2026-12-20, [media plan 53](completed/53-remove-legacy-control.md)
moved the choice of speakers to the provider. Local volume uses the
player's sinks. A `Theater` chooses between those sinks and a
receiver with `spec.volume.target`. The open question is how a
provider could follow the sound automatically when the allocation
changes. The proposal below describes the original screen match.

## The problem

`volumeDevices` (`volumedevices.go`) chooses the devices that set one
unit's level. It returns the `Receiver` the unit's screen matches,
while that `Receiver` is `Reachable`. Only when no reachable `Receiver`
matches does it return the unit's `Sink` objects.

The screen alone decides. So in a room where the picture goes through
the receiver and the sound plays on a Bluetooth speaker, a volume press
moves the receiver, and the speaker that plays the sound does not
change. The same happens when the unit's sound goes to the machine's
analog jack or to a USB DAC while the picture goes through the
receiver.

Power and input are correct in that room. They follow the picture,
because the receiver carries the picture to the TV. Only the level
follows the wrong path.

## The design

For a receiver in the video path, the `Receiver` will set the level
only when it carries the unit's sound. The operator will treat it as
carrying sound when one of the unit's sinks is an HDMI
output whose `monitor.liken.sh/id` attribute equals the monitor id of
the unit's screen. audio-operator publishes that attribute from the
output's ELD block (`addMonitorAttributes` in
`audio-operator/devices.go`), and display-operator publishes the
screen's monitor id from the same EDID. A receiver in the path presents
its own EDID and ELD, so both ids name the receiver.

`volumeDevices` then reads two facts where it reads one today:

1. The `Receiver` that the unit's screen matches, as now.
2. Whether any of the unit's allocated sinks names the same monitor id.

| Screen matches a reachable `Receiver` | A sink names the screen's monitor | The level is set on |
|---|---|---|
| yes | yes | the `Receiver` |
| yes | no | the `Sink` objects |
| no | either | the `Sink` objects |

The Bluetooth speaker carries no monitor id, so it never names the
screen's monitor, and the level goes to its `Sink`. A unit that plays
through both the receiver's HDMI output and a second sink sets the
level on the `Receiver`, because the receiver carries the main sound.

When the receiver carries the picture to the panel, power and input
will still follow the screen alone.

## A receiver that takes its sound from the panel

Proposed on 2026-11-21, as a stub. Nothing is built.

A `Player` reports one `Receiver` in `status.receiver`, and its CRD
describes that field as the `Receiver` that the `Player`'s video goes
through. That is true when the machine's HDMI cable goes into an A/V
receiver and the receiver's output goes to the TV. It is false in a
room where the machine's HDMI cable goes to the TV, and the TV sends
its sound to an amplifier over an optical cable. No picture goes
through that amplifier, and the sound reaches it after the panel.

The operator finds a `Player`'s `Receiver` from the machine that draws
the screen and the monitor id of the screen, which an entry of the
`Receiver`'s `spec.inputs` names. Both rooms match that way, so
`status.receiver` has the same fields in both: `name`, `input`, and
`reachable`. No field of the `Player` or of the `Receiver` says
whether the receiver is before the panel or after it.

In the room with the optical cable, a match between the sink and the
screen identifies the TV. The operator still needs to decide which
device should set the level.

## What the design must answer

* In `screen.go`, `screenFor` calls `screenOfClaim`, which uses
  `screenOfDevice` to read the monitor id from the allocated
  display device. The sinks need the same read from the allocated audio
  devices. Check that the claim's allocation exposes the sink device's
  attributes to `media-operator` the same way, or that `Player.status.sinks`
  can carry the id.
* A receiver in standby can stop presenting its ELD. Check whether the
  sink's attribute stays published while the receiver sleeps, so that a
  press in that window does not move to the sinks.

For a receiver that takes its sound from the panel, these questions
are still open.

* Should a person state where the receiver is in `spec.inputs` of the
  `Receiver`, or should `equipment-operator` infer it from what the
  driver can do? A WiiM amplifier passes no video.
* Does `status.receiver` keep its meaning, with a second field for a
  receiver that takes its sound from the panel, or does it gain a
  field that says which it is? With a second field, no reader needs a
  rule that depends on a value.
* What should power and input follow in this room? Does the rule for
  the level above already cover it?

## How it will be proved

A table test of `volumeDevices` covers the three rows above, with a
`Receiver`, a `Display`, and a sink device built from fixtures. A
fourth case covers a unit with both an HDMI sink on the receiver and a
Bluetooth sink, and expects the `Receiver`.
