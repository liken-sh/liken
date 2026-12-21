# 101, Set a speaker's volume without a Player

Proposed and built on 2026-12-20. The hardware drill has not run.

A mixing desk and a media remote can set the same speaker to the
same level. They can take different steps to get there. In
[root plan 77](77-the-media-bus-stops-at-media-operator.md) a
`Sink` took its volume requests from a player session. Audio never
used the player's identity. Only Media enforced the maximum, so a
different client could ask for a louder level.

## One command for any client

A client with permission to patch `sinks/status` will send a merge
patch with a complete `status.commands.volume`. It will give the
absolute `level` in whole percentage points, `mute` as a boolean and
a fresh RFC 3339 timestamp in `at`. Clients can take turns without
claiming the field by server-side apply. Each write replaces the
previous target. A client that bases a change on a reading can include
the resource version to detect a concurrent write.

Audio will recognize a command by a change in its timestamp. It will
apply the latest target once and report the level and mute in
`status.observed`. It will skip the command present at startup or when
the speaker moves to another machine. Putting each
press in `spec` would change a declaration managed by GitOps. Replaying
the last press could undo a later adjustment at the speaker.

## Where the limits apply

Audio will limit its writes to `Sink.spec.volume.max`, including
the initial level for a new node and a request from any client. A
claim will no longer set a Bluetooth speaker to full volume. When
a codec change rebuilds the node, a quieter physical volume will
stay put unless the owner declared a level. Lowering the maximum
will bring a known louder level down. Raising the maximum will
leave the speaker alone. This limit applies to Audio's
writes. A physical knob, a separate PipeWire client and the device's
own startup behavior are outside its control.

Media will calculate steps from `Player.spec.sinks[].volumeStep`,
defaulting to five percentage points. It will keep using the sink
maximum to calculate a target while a key repeats. An external
provider still supplies its own scale.

A held key can move the target several steps ahead of the speaker.
An earlier report from the same client must let the hold continue.
Once Audio reports a different client's command, Media will drop its
pending target. Otherwise a volume-down press can turn up a speaker
that another client just quieted and muted.

## Verification and adoption

Check the actual patches and device writes, including successive
clients, a held key, a moved device, a restart and a change to the
maximum. Check that a step change preserves the selected sink.

Coordinate both operators and their CRDs in one maintenance window.
Move any custom `Sink.spec.volume.step` to the corresponding player
entries and remove the old field. During a mixed rollout the two
versions use different command fields, so pause local volume control
until both are current. On hardware try a quiet level, hold volume
down, release it, then use the speaker's own button and check that
the adjustment survives a new claim.
