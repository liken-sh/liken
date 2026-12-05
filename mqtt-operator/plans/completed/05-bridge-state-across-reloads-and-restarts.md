# 05, Bridge state across reloads and restarts

Proposed and built on 2026-12-04. The drill has not run again on
`liken-1` with the operator that this plan builds.

On 2026-12-05, [plan 07](07-retained-messages-on-a-volume.md) moved
each managed broker to a `StatefulSet`, and the pass wakes the
connection when the `StatefulSet` gets an available pod. Its drill
showed that Mosquitto does not save a bridge's retained state, so the
design here holds for a broker with a volume too.

[Plan 02](02-bridges.md) sets a `Bridge`'s `Connected`
condition from the state that Mosquitto in the local end's pod
publishes for the bridge's connection. A fault-injection drill on the
physical testbed `liken-1` on 2026-12-04 found four cases where the
condition said something that was not true. This plan changes how the
operator names a connection, reads its state, and connects to the
local broker again.

## The problem

**A removed connection keeps its retained `1`.** When a reload
removes a bridge, Mosquitto 2.1.4 sends the remote end a DISCONNECT
and publishes nothing on the local state topic, so the last state
stays retained, and it is usually `1`. The connection name of plan 02
is a digest of the settings, so a `Bridge` that goes back to earlier
settings gets its earlier name. The operator then read the old `1` at
once. On `liken-1` the `Bridge` said `Connected` for its earlier
settings at 02:32:47 UTC, and Mosquitto loaded them at 02:33:31. The
condition never said `Connecting`, and it kept the
`lastTransitionTime` of the connection before.

**Each attempt to connect starts with `0`.** Mosquitto publishes `0`
on the state topic when a bridge's attempt to connect starts, and `1`
when the connection opens. The operator read each `0` as
`Disconnected`, so every new or changed bridge posted a Warning
`Event` and was `False` for about a second before it was `True`.

**A restart of the operator moved every condition twice.** A pass
that ran before the operator's connection to the local broker had
delivered the retained states wrote `Connecting` for each `Bridge`,
and the next pass wrote `Connected` again. Five restarts of the
operator on `liken-1` posted 10 `Event`s on one `Bridge` from
02:36:00 to 02:36:18 UTC, and each pair reset `lastTransitionTime`.

**The connection to the local broker kept its longest wait.** The
wait before the next try started again from 1 second only after a
session longer than 5 minutes, and nothing ended the wait when the
broker came back. On `liken-1` the local `Broker` was `Available`
again at 03:30:10 UTC, and its `Bridge` said `StateUnavailable` until
03:35:08.

## The design

**A connection name is never used twice on a broker.** The name is
`<bridge>-<digest of the settings>-<digest of a version>`. The second
digest is of the `resourceVersion` of the `Secret` `<broker>-bridges`
at the pass that first writes the name. Each pass reads the `Bridge`'s
connection from `bridges.conf` in that `Secret`. When that name starts
with the digest of the current settings, the name stays. Otherwise the
name is new, and the version gives it an end that no earlier name of
the `Bridge` had. A name that leaves the file never comes back, so a
retained state on a name in the file is about the settings that the
file gives that name. A name with no version at its end, which an
earlier release wrote, stays while the settings stay, so an upgrade of
the operator renames no connection.

**`status.connection`** names the connection that the `Connected`
condition is about. A person can subscribe to
`$SYS/broker/bridges/<connection>/state` and read the lines of
Mosquitto's log that name it.

**A `0` is `Disconnected` only after a `1`.** The operator records,
for each connection, whether a `1` arrived in the session. A `0`
before it is `Connecting`, and a `0` after it is `Disconnected`. After
a restart of the operator, the condition in the status takes the place
of that record: a `0` is `Disconnected` when the status names the same
connection and the condition said `Connected` or `Disconnected`.

**The condition waits for the retained states.** Until the operator's
first try to connect to the local broker ends, the pass keeps the
condition that the status contains, when the status names the same
connection. MQTT marks no end of the retained messages of a
subscription. Mosquitto 2.1.4 handles the packets of a client in
order. Its handler of a SUBSCRIBE writes the SUBACK, and when the
socket takes the SUBACK whole, it writes the retained messages before
it returns. So the operator sends a PINGREQ after the SUBSCRIBE, and
the PINGRESP marks the end of the retained messages. The report of the
session goes to the pass in one update, with every retained state in
it. When the socket's buffer is full, Mosquitto writes the retained
messages later, and a restart can still post a `Connecting` and a
`Connected`. No drill has shown that case.

**The wait starts again after a session that stayed open.** A session
that stayed open for a second or longer resets the wait to 1 second,
as the `operators` skill asks of a watch. When the local `Broker`'s
`Deployment` gets an available pod, the pass wakes the connection,
which tries again at once.

The `Connected` condition keeps its reasons. `Connecting` now covers
a bridge whose attempts fail before its connection ever opens, and
the troubleshooting guide says to read Mosquitto's log for it.

## Alternatives

- **The retain flag.** Mosquitto sets the retain flag on a message
  that a new subscription delivers, and clears it on a message to a
  subscription that exists, as MQTT 3.1.1 section 3.3.1.3 requires.
  The drill's `mosquitto_sub -F '%r'` showed both. A retained `1` of a
  running bridge and the retained `1` of a removed one have the same
  flag, so the flag cannot tell them apart. A record of the names that
  came back while the session was open fails when Mosquitto never
  loads the settings in between, and the `Bridge` then stays
  `Connecting` with no message to come.
- **Clear the old state.** Mosquitto refuses a client's publish under
  `$SYS` except on `$SYS/broker/connection/+/state`
  (`acl__check_dollar`), so the operator cannot clear the retained
  state of a removed connection.
- **The `Bridge`'s generation in the digest.** It renames every
  connection at the upgrade, and the reloader of plan 04 restarts
  Mosquitto when a change ends two or more bridges. It also misses a
  change of the remote `Broker` that goes back to an earlier address.
- **A wait after the SUBACK.** A timer that waits for the retained
  messages to arrive is a guess, and the root `AGENTS.md` allows a
  timer only as a clock.

## Proof

Tests with the fake local broker in a `synctest` bubble reproduce
each case first. A `Bridge` that goes back to earlier settings is
`Connecting` until a new name reports `1`. A new connection's `0` and
then `1` post the `Event`s `Connecting` and `Connected` only. A
restart of the operator posts no `Event` for a `Bridge` that is
`Connected`, `Disconnected`, or `Connecting`, also when the retained
messages arrive a second after the SUBACK. The connection tries again
within 3 seconds after a session of a minute, and within 2 seconds
after the local `Deployment` becomes available. The drill on `liken-1`
will run the cases again on the physical machine.
