# 24, Choose a receiver input without a Player

Proposed and built on 2026-12-20. Hardware drills are pending.

A client that wants to listen to a source needs to know whether the
receiver can enter standby and how to select the input. Today it has
to invent a player session. This step of [equipment plan 22](../22-independent-equipment-controls.md)
will expose the driver's capabilities and accept a single request
in `Receiver.status.commands.route`. Volume and mute will keep their
own command so a key press cannot replace a pending input change.

A route will carry an ID, a timestamp and any of `power`, `input` and
`soundMode`. The operator will validate the whole request before
sending power, input and mode in that order. It will require a fresh
request to begin, but will allow an accepted power-on up to ten
seconds to bring the receiver up before selecting the input.
A request to select an input without power will leave a sleeping
receiver alone. If that input is already selected it will also
leave the sound mode alone. Standby must stand alone.

A receiver can still report standby after the driver accepts a
power-on command. An immediate standby request must reach the
receiver even though the last reading matches it. The operator
will remember unconfirmed changes when comparing a new request
with the latest report. It will never retry a command on a timer.

A session can already switch inputs. Until the handoff in equipment
plan 22, a receiver with a session will reject direct routes, even
when the player sleeps. A new session or a change to declared power
will take precedence over unfinished work. A route will leave
`spec.power` and the record of settled power alone. Reconnecting,
restarting or losing the result of a write must never repeat a send.

Tests will check the order of commands on the wire and silence on a
restart, a manual adjustment, an invalid request or a change of owner.
On an idle receiver without a session, try a power-on with an input,
select a different input by hand and restart the operator. Check the
receiver and its status before testing standby on a driver that
supports it.
