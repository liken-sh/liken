# 117, Step the clock at a late first sync

Milestone 117. Proposed and built on 2027-01-01. The unit tests cover
it. No lab or hardware drill has run.

## The problem

[Milestone 7](07-cluster-time.md) steps the clock once, before k3s
starts, and only slews it after that. The boot step gives up after
about 6 seconds, so that a dead network cannot block a boot. A power cut
that restarts a wifi machine and its access point together leaves the
machine with no network at that moment. It then runs on the hardware
clock, and the kernel slews about 0.5 ms per second. On a home cluster,
two such machines booted 1.4 and 3.6 seconds off, and after 32 minutes
they were still 0.6 and 2.7 seconds off. `ClockSynchronized` stays
`False` for all of that time. A hardware clock that is hours wrong would
never be corrected.

## The design

The first measurement of a boot may step the clock, whenever it comes.
When the boot step got no answer, the discipline loop steps the clock at
its first answer if the offset is 128 ms or more, and writes the
hardware clock after the step. The offset must be that large even after
taking off half the round trip, which is the most that a slow link can
add to it. Otherwise a slow first answer could step a correct clock
wrong. Such an answer is slewed, as before. Every later correction is a slew, so a
source that goes wrong later still cannot make the time jump.

This accepts a step while k3s runs, which milestone 7 ruled out. The
step happens at most once, and only on a machine that has had no time
source since it booted. `chronyd` makes the same exception with
`makestep`, and `ntpd` with `-g`. Log timestamps can jump or repeat at
the step, and a certificate issued in the seconds before a backward step
can look like it is from the future for that long.

## Set aside

- **Wait longer before k3s starts.** Every boot without a network would
  wait for the whole limit, and a network that returns after the limit
  would leave the same fault.
- **Slew faster**, by changing the clock's tick length. It corrects
  seconds in less time, but not hours, and it makes every duration on the
  machine wrong while it runs.
- **Step at any large offset.** One bad answer could then make the time
  jump on a healthy machine.
