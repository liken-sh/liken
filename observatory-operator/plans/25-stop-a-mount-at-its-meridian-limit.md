# 25, Stop a mount at its meridian limit

Proposed on 2026-12-22, and revised the same day after a second reader
checked it against the code, INDI's source, and the source of Ekos.
Nothing is built.

## The problem

A German equatorial mount follows a target from the east to the west,
and at the meridian the telescope is beside the pier with the
counterweight level. If the mount goes on tracking, the counterweight
rises and the telescope swings down toward the pier or the tripod. A
long telescope hits it. The way out is a *flip*: the mount turns both
axes half way around and points at the same target from the other side
of the pier.

Some mounts have a limit in their own firmware, and some don't. Nothing
in this operator stops one. A review on 2026-12-22 followed a session of
`astrophotography-operator` that imaged one target to 5.6 hours past the
meridian with one slew. A person with KStars gets a flip from Ekos, and
still has nothing that stops the mount when Ekos has crashed.

The operator also never sets a mount's clock. A mount computes the
meridian from its own clock and location, and a hand controller with a
flat battery wakes up in the wrong year.

## The design

### The mount declares its limit

`Mount.spec.meridian` is optional. An owner whose mount flips sets it:

```yaml
spec:
  meridian:
    limit: 20m
```

`limit` is the hour angle at which the mount stops, as a time: `20m` is
5 degrees past the meridian. It can be zero. It can be negative, for a
telescope that touches the pier before it gets there. An owner measures
it: they slew to a target near the meridian, watch the telescope, and
stop before anything touches. The guide says how, and says that the
limit must be later than the point at which the mount's own firmware
agrees to flip. With no `spec.meridian`, the operator does nothing at
the meridian, which is right for a fork mount or an altitude-azimuth
mount.

The same limit applies at the lower meridian. On the other side of the
pier, the counterweight rises again after an hour angle of 12 hours,
which a target near the pole reaches.

The angle at which a telescope touches depends on the declination too.
Professional mounts are described with a table of limits by
declination. `limit` stays the simple form, and a table can join it as
another field without a change to this one.

### The operator stops the mount there

- **It acts for every holder**, while a session has the mount
  connected, in every phase of the reservation.
- **It sets a timer for the moment of the limit.** INDI's telescope base
  sends coordinates only when they change by more than 0.1 arcseconds,
  so a mount that tracks well sends none while its hour angle grows. A
  check at each reading would never run on the best mounts. Each new
  position or side sets the timer again.
- **It turns tracking off, and then stops PHD2's capture**, because a
  guide pulse would still move the mount.
- **It never interrupts a move.** In INDI's telescope base, `TRACK_OFF`
  during a slew or a park makes the driver forget that move, and one
  driver then stops both motors. So the operator sends it only when
  neither the coordinates nor `TELESCOPE_PARK` are `Busy`, and never
  while a park of its own runs. When a move ends, it checks again.
- **It never starts a flip.** A flip is a large move, and the holder
  knows whether an exposure is running. A holder that turns tracking on
  in the same place gets 30 seconds, because clients do that just before
  a slew, and then the operator stops it again.
- **It computes the hour angle itself**, from the mount's position, the
  site's longitude, and the sidereal time. The formula for the sidereal
  time is one line, and a limit that protects the equipment shouldn't
  depend on a sidecar.

### Which side the telescope is on

- INDI's `PIER_WEST` means that the mount is on the west of the pier and
  points east, in both hemispheres.
- **A side changes only with a slew.** Some drivers compute the side
  from the position instead of reading it from the mount, and report a
  new side at the meridian with no flip. When the side changes with no
  slew, the operator keeps the old one.
- **When the driver reports no side**, the operator takes it from where
  the last slew ended. A slew that ended between the crossing and the
  limit could have left the mount on either side, and the operator then
  assumes the dangerous one. The side is in the status, so an operator
  that restarts still has it.

### What a holder can read

`Mount.status.meridian` has the `side` that the telescope is on, `East`
or `West` of the pier, whether the driver `Reported` it or the operator
`Derived` it, and `limitTime`, when the mount reaches its limit at its
present target, to the whole minute. After a flip, that is the lower
meridian. It is absent when the target sets first.
`astrophotography-operator` plans its frames and its flip with these
([its plan
14](../../astrophotography-operator/plans/14-flip-at-the-meridian.md)),
and imports the function that computes them.

The condition `WithinMeridianLimit` is `True` while the mount is inside
its limit, and `False` with the reason `TrackingStopped` after a stop.
It is `Unknown` with these reasons:

- `NotConnected`.
- `CannotStop`: the driver has no `TELESCOPE_TRACK_STATE`, or it didn't
  report the stop. Some drivers in INDI's own tree have none. The
  holder and the owner then know that nothing protects this mount.
- `NoLimit`: `spec.meridian` is missing, and the driver reports a German
  mount, `EQ_GEM` in `TELESCOPE_MOUNT_TYPE`, with the state `Ok`. In any
  other state, that is only INDI's default.

A turn to `False` or to `CannotStop` posts a Warning `Event`.

### The mount gets the time

`Configure` writes `TIME_UTC`, with `UTC` and `OFFSET` together, before
the site's location.

- A driver that refuses it, as the driver of a Celestron mount does once
  the mount is aligned, gets a note in the step's summary, and
  `Configure` goes on. The same holds for the location, which that
  driver refuses in the same way.
- After a reconnect in the middle of a session, the operator writes the
  time only when the mount's own is wrong.
- `spec.timeSource: Mount` leaves the clock alone, for a mount with a
  GPS or a time server of its own. A mount whose `ACTIVE_GPS` names a
  `GPS` gets no time from the operator either.
- When the node's clock isn't synchronized, the operator doesn't write
  it, and says so.

## Set aside

- **A default limit.** The safe angle depends on the telescope, the
  pier, and the declination, and only the owner can look.
- **Park at the limit.** A park moves the telescope through the place
  where it may already be touching.
- **A limit in altitude.** A telescope with a horizon needs one too, and
  it protects against other things. It would be its own field.

## Proof

Unit tests with the fake INDI server cover both hemispheres, both
meridians, a mount that sends no coordinates for an hour, one that
reports its side, one that computes it, and one that reports none, a
restart of the operator near the limit, a rain park and a slew that run
at the moment of the limit, a mount that can't stop, and a holder that
turns tracking on again. A drill on the `lab` fleet uses the telescope
simulator, whose upstream driver simulates a pier side and a late flip,
with a plain INDI client as the holder.
