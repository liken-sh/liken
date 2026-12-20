# 25, Read and change TV power without a Player

Proposed and built on 2026-12-20. Hardware drills are pending.

A TV can go into standby without telling anyone on the bus. The last
power report can still say `On`. Today only a player session can ask
for a fresh reading.

This step of [equipment plan 22](../22-independent-equipment-controls.md)
will let a client request one fresh reading, a wake or standby through
`Television.status.commands.power`. Display selection will follow separately.

Only the command adapter will act, and only for the `Television`
whose `InCharge` condition is true. A session, even a sleeping one,
or an outstanding `spec.power` will take precedence. A direct command
will leave the record of applied generations alone. The node will
skip requests it finds when it starts, regains ownership or recovers
its watch. A lost result must never restart the sequence.

The node will claim a fresh request with a conditional `Started`
result. A watch can still show the old owner after a bus changes to
`Listen`. Before each direct transmission the node will check the
current bus, command adapter and TV with the API server. A read can
share a query already on the wire. If the TV misses that query, the
result will omit power even when the last report says `On`.

`On` and `Standby` will share the existing bounded power sequence.
A request expires if it waits five seconds to start. A TV can take
longer than that to wake. A new command, a session or a change of
owner will stop further attempts. The node will send neither Active
Source nor System Audio Mode Request. Image View On can itself change
a TV's input.

Tests will check the frames on the bus, silence after a restart or
loss of ownership, and a failed read after a good one. On an idle
TV without a session, compare a read with the screen, wake the TV,
then use the remote to put it in standby. Restart the node and check
that the TV stays off. Test a separate standby request after waking
the TV again.
