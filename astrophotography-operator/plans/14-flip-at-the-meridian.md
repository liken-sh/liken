# 14, Flip at the meridian

Proposed on 2026-12-22. Nothing is built.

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

The runner reads `status.meridian` of the `Mount`, before each frame. A
mount with no `spec.meridian` never flips.

- **No frame crosses the limit.** The runner doesn't start a frame that
  would still be running at `limitTime`, readout included.
- **The flip happens as soon as that rule stops a frame**, or at once
  when the target has already crossed the meridian. A flip only works
  after the crossing, because the mount chooses the side by where the
  target is. So before the crossing the runner stops the guider and
  waits for it, with the reason `WaitingForMeridian` in the `Imaging`
  condition. The longest such wait is about one frame.
- **A flip is a slew to the same target.** When the driver defines
  `FLIP` in `ON_COORD_SET`, the runner sets it for that slew. For every
  other driver, it slews as usual. The runner then reads the side. If it is
  still the old one, the runner tries again each minute until
  `limitTime`, because many mounts flip only some minutes after the
  crossing.
- **Then the runner starts over on the target:** it centers, corrects
  PHD2's calibration, and starts guiding on a new star. PHD2 corrects
  its own calibration when the mount reports the pier side to it. For a
  mount that doesn't, the runner calls `flip_calibration`.
- **A flip that failed releases the target** with the reason
  `FlipFailed` and a time to retry, as [plan
  13](13-a-failure-costs-minutes-and-not-the-night.md) does for a slew.
  The runner can choose a target that is still in the east, or one that
  is already well past the meridian.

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
servers: a frame that would cross the limit, a mount that flips late, a
mount that never flips, a mount that reports no side, and a restart of
the operator during the flip. A drill on the `lab` fleet flips the
telescope simulator with `simulatePierSide` during a guided session,
and compares the solved centers before and after.
