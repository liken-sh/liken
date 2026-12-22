# 25, Stop a mount at its meridian limit

Proposed on 2026-12-22. Nothing is built.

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

`limit` is how long after the target crosses the meridian the mount may
track without a flip. It is a time, because the sky turns at a constant
rate, and it can be zero. An owner measures it: they slew to a target
near the meridian, watch the telescope, and stop before anything
touches. The guide says how. With no `spec.meridian`, the operator does
nothing at the meridian, which is right for a fork mount or an
altitude-azimuth mount.

### The operator stops the mount there

- While a session has the mount connected, the operator turns tracking
  off when the mount points more than `limit` past the meridian from the
  side it had before the meridian. It does this for every holder.
- It takes the side from `TELESCOPE_PIER_SIDE`. INDI's `PIER_WEST` means
  that the mount is on the west of the pier and points east, in both
  hemispheres. For a mount that doesn't report one, the operator derives
  the side from where the last slew ended, and records it in the status,
  so an operator that restarts still has it.
- To stop is the only thing it does. It never starts a flip, because a
  flip is a large move, and the holder knows whether an exposure is
  running. A holder that turns tracking on again in the same place is
  stopped again.
- The hour angle comes from the mount's position and the sidereal time.
  One answer of the `sky` sidecar gives the sidereal time for a whole
  night, so the check does a sum for each reading, and a sidecar that
  stops during the night can't turn the check off. Until the first
  answer, the operator says in the condition below that it isn't
  watching the limit.

### What a holder can read

`Mount.status.meridian` has the `side` that the telescope is on, `East`
or `West` of the pier, whether the driver `Reported` it or the operator
`Derived` it, and `limitTime`, when the mount reaches its limit at its
present target. `astrophotography-operator` plans its frames and its
flip with these ([its plan
14](../../astrophotography-operator/plans/14-flip-at-the-meridian.md)).

The condition `WithinMeridianLimit` is `True` while the mount is inside
its limit, `False` with the reason `TrackingStopped` after a stop, and
`Unknown` with the reason `NoSiderealTime` or `NotConnected`. It is also
`Unknown`, with the reason `NoLimit`, for a mount with no
`spec.meridian` whose driver reports a German mount, `EQ_GEM` in
`TELESCOPE_MOUNT_TYPE`. A turn to `False` posts a Warning `Event`.

### The mount gets the time

`Configure` writes `TIME_UTC` with the node's clock, and then the site's
location, as it writes the location now. It does this at each connection,
and only for a mount that defines the property. A mount with a GPS of
its own, named in its `ACTIVE_GPS`, keeps the time of its GPS.

## Set aside

- **A default limit.** The safe angle depends on the telescope, the
  pier, and the declination, and only the owner can look.
- **Park at the limit.** A park moves the telescope through the place
  where it may already be touching.
- **An hour angle on each side.** A mount that starts before the
  meridian on the far side moves away from trouble as it tracks.

## Proof

Unit tests with the fake INDI server cover both hemispheres, a mount
that reports its side and one that doesn't, a restart of the operator
near the limit, and a holder that turns tracking on again. A drill on
the `lab` fleet uses the telescope simulator with
`spec.simulatePierSide` and a limit of zero, and a KStars or a plain INDI
client as the holder.
