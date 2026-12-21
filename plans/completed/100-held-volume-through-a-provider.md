# 100, Keep the volume moving while a key is held

Proposed and built on 2026-12-20. The tests cover a feedback
conflict during a hold and a provider handoff. A person confirmed smooth
repeats on a second receiver. A retest on the first is pending.

After the switch to [Theater](99-theater-operator.md), the
volume sometimes jumped several steps during a hold. One home trace
showed 40 conflicts in Theater over about 11 seconds. Two consecutive
receiver writes were 415 ms apart and differed by six points. Media
also reported a conflict writing the player control.

Keep the player's existing cadence and volume ceiling. A hold sets a
series of absolute targets. If several arrive before the receiver
catches up, use the newest one. Replaying the backlog could keep
raising the volume after the person releases the key.

Media needs to distinguish a report of the new level from a change of
provider. Check that the player, screen, provider, session, lease and
volume scale still agree before carrying a hold through an update.
Stop the hold on loss of control.

Theater checks ownership before sending a command. Independent reads
can run together. Check every result and keep the version check on the
write. A room change, a watch gap or an expired request must still
prevent a stale command.

Test a concurrent level report during a hold and a real handoff.
Introduce delays in the in-memory API server and check how soon the
newest target reaches a receiver. On hardware, pause playback, hold
volume down briefly and release. Compare the spacing of the commands
and check that the level settles. Do not turn up to the ceiling to
test the limit.

## What the tests showed

With a 20 ms delay on each ownership read, the first volume command
missed the 100 ms interval. Checking the six resources concurrently
met the deadline. A receiver update ahead of its watch still delayed
a press. One immediate pass on a conflict with pending volume let the
newest target win. A second conflict returns to the usual retry delay.

When a level report raced a player update, Media could lose the
control acknowledgment and stop processing repeats until release.
That happened both before the API server accepted the write and
before its response arrived. With the fix, each test reached the
next half step. A delayed conflict could also leave an expired request
for the next pass. Media dropped it in the five-second expiry test.

## Hardware check

The [volume build](https://github.com/liken-sh/liken/commit/275a2fe0e59d07e578f78476d17b90e0e092ee98)
ran on both clusters. On a second receiver, four presses including
holds produced 22 requests from Theater and 22 volume writes. The
last requested, reported and hardware levels agreed. The listener
reported smooth changes. Timing still varied and conflicts still
occurred. The two receivers use different protocols and step sizes,
so these runs cannot establish a latency improvement on the first.
