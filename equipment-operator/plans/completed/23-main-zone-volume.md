# 23, Change the main volume without a Player

Proposed and built on 2026-12-20. The live drills on both receiver
protocols are pending.

The first development build for [root plan 99](../../../plans/completed/99-theater-operator.md)
will let a person try the volume control in
[equipment-operator plan 22](22-independent-equipment-controls.md)
without moving a room or deploying another controller.

A client will replace `Receiver.status.commands.volume` with a unique
`id`, an RFC 3339 `at` timestamp and either an absolute `level` in
receiver units, a boolean `mute`, or both. An omitted field will stay
untouched. A new request must be less than five seconds old. This
deadline will bound how late a press can arrive after a watch gap.
The operator will send no power or input command.

The controller will feed both kinds of request to the existing
main-zone volume queue. Separate senders could race each other during
a held key. The newest valid request will replace the whole pending one.
An invalid direct request will leave a pending session press alone.
If the same snapshot introduces both, the existing session request
will win to preserve current behavior. On startup or replacement, the
first direct request found on the object will be a baseline. A change
of address will never move a queued command to a different receiver.

The controller will report results as in equipment-operator plan 22.
No client will depend on a result for a superseded or missed request.
A `Sent` result will mean the driver accepted the command. Check
`status.zones.main` and the receiver itself during the drill. The
Denon driver queues a write, and the WiiM driver records the level
on acceptance before the next read.

A combined request can unmute at the old level if a receiver refuses
the volume change. Before unmuting, the controller will check that
the driver reports the requested level and the request is still
current. If either check fails, it will skip the unmute. When a client
asks to mute and set a level, the controller will confirm mute before
changing the level. Both drivers will track which readings are current.
A Denon can reply with power before it reports the level and a WiiM
can return its device status while the playback request fails.

Tests check the wire with and without a session, a muted receiver,
zero and false values, a burst spanning the two clients, a replaced
object and a restart after a manual adjustment. The first live drill
will lower the level slightly, restore it at the knob, restart the
operator and check that the manual choice survives.
