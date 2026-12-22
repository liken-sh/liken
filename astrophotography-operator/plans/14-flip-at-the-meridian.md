# 14, Flip at the meridian

Proposed on 2026-12-22, and revised the same day after a second reader
checked it against the code and the sources of INDI, PHD2, Ekos, and
N.I.N.A. Nothing is built.

## The problem

The operator slews to a target once, and images it until the work ends.
A German equatorial mount has to *flip* to the other side of its pier
when a target crosses the meridian, or the telescope runs into the
pier. A review on 2026-12-22 followed a session that imaged M42 to 5.6
hours past the meridian with one slew.

`observatory-operator`'s [plan
25](../../observatory-operator/plans/25-stop-a-mount-at-its-meridian-limit.md)
stops the mount at the limit that its owner declares. That saves the
telescope, and ends the target's night at the time when it is highest.

## The design

The runner knows the side of the pier and the moment of the limit from
plan 25's function, and reads the mount's side over INDI. A mount with no
`spec.meridian` never flips.

- **No frame crosses the limit.** The runner doesn't start a frame that
  would still be running then, readout included. The same check covers
  the horizon and the end of the reservation. When the limit is set and
  `WithinMeridianLimit` is `Unknown`, no frame starts that would cross
  the meridian.
- **The flip happens at the first frame boundary after the crossing**,
  and not at the last moment before the limit, so that there is time to
  try again. Ekos does the same. When no frame fits before the limit and
  the target hasn't crossed yet, the runner stops the guider and waits
  for the crossing, with the reason `WaitingForMeridian` in the
  `Imaging` condition.
- **A flip is a plain slew to the same target**, because the mount
  chooses the side by where the target is. When the side stays the
  same, the runner tries again every 4 minutes until the limit, because
  many mounts flip only some minutes after the crossing. When a driver
  has `FLIP` in `ON_COORD_SET`, the second try uses it. It isn't the
  first choice, because one driver then ignores the coordinates and only
  changes the side. The runner always sets `TRACK` again afterward.
- **For a mount that reports no side**, the runner takes a slew that
  ended after the crossing as a flip, as Ekos does. Centering then
  confirms where the telescope points, and can't confirm the side.
- **Then the runner starts over on the target:** it centers, and starts
  guiding on a new star. Autofocus will go before the centering when a
  plan brings it.
- **A flip that failed releases the target** with the reason
  `FlipFailed`, and the runner chooses again. A target in the east, or
  one that is already well past the meridian, can still be imaged.

### PHD2's calibration

PHD2 corrects its calibration for the side by itself, when it starts to
guide, if it knows the side at the calibration and the side now. The
runner never calls `flip_calibration`, because a second correction
drives the star away.

When the mount reports no side, PHD2 can't correct anything. This isn't
only a matter of the flip: a slew from a target in the east to one in
the west changes the side too, and PHD2 keeps its calibration between
sessions. So for such a mount, the runner clears the calibration when
its session starts and at each change of side. PHD2 then calibrates
again, which takes a few minutes.

### What the frames say

The frames after the flip are upside down compared with the ones before
it. Stacking programs handle that. The catalog line records the pier
side of each frame, because flat frames may differ between the sides.
An `Event` on the `Reservation` says when a flip ends and how long it
took.

## Set aside

- **Flip early, before the crossing.** The mount would then point past
  the meridian from the other side, and only some mounts accept that.
- **Image another target during the wait.** Two more slews and
  centerings take longer than one frame does. [Plan
  11](11-the-scheduler-chooses-by-the-sun-the-moon-and-the-work-left.md)
  can weigh that for a target with frames of an hour.

## Proof

Unit tests run a target through the meridian on the fake INDI and PHD2
servers: a frame that would cross the limit, short frames, a mount that
flips late, a mount that never flips, a mount that reports no side, a
target that starts past the meridian, one that never reaches it, and a
restart of the operator during the flip. A drill on the `lab` fleet
flips the telescope simulator during a guided session, and compares the
solved centers before and after.
