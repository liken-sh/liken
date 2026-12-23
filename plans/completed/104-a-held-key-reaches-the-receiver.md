# 104, A held key reaches the receiver

Proposed and built on 2026-12-22. All of it ran on a home cluster with
a Denon the same day, and the hardware check below has the results. An
input or power press during a hold has run only in tests.

[Plan 100](100-held-volume-through-a-provider.md) kept Media and
Theater working through conflicts while a key is held. The volume on a
Denon still froze and then jumped. On a home cluster, Theater wrote 116
volume commands in one evening and `equipment-operator` sent 66 of them.
One hold of 24 commands reached the receiver as four changes, the
largest of 16.5 points. Before the move to Theater, the same receiver
changed about every 100 ms, by at most two points at a time.

## Three causes

`equipment-operator` recorded `Started` on the `Receiver` before each
send, then read the object again and gave up if a newer command had
arrived. A held key replaces the command about every 100 ms. When the
API calls took about that long, each command was cancelled by the next
one and the receiver heard nothing until a gap in the presses.

Theater also used the receiver's reported maximum as a ceiling. A
Denon's maximum moves with its volume: 86 at a level of 70, and 70.5 at
42. Below a level of about 45, it fell under a configured ceiling of 72.
Media treats a new ceiling as a new volume scale and ends the hold until
the next press.

Theater handled a press inside its pass over the whole room. A pass
makes several API calls in a row, and each level that the receiver
reports in the meantime makes the pass start over.

## Design

`equipment-operator` will send the newest volume command without an API
call in the way. A newer command will replace one that is waiting, and
will never cancel one that is being sent. The operator will write the
result afterward, on a separate path, and only while the command is
still the current one. The watch will put a command straight in the
queue, because a pass over every `Receiver` can wait for a status write
and then for its own read. A new limit or a withdrawn command will drop
one that is waiting.

Volume will no longer use `Started`. It kept a second leader from
repeating a command whose result was lost. A new leader already skips
every command it finds at startup, a command expires after five seconds,
and a volume command names an absolute level, so a repeat sets the same
level again. A route can power equipment on and a repeat can undo
someone's choice, so routes and televisions will keep `Started`.

A command that sets both level and mute will still confirm the quieter
change first.

Theater will give volume a path of its own too. Its pass will still
decide whether it controls the room. While it does, a press will go
from the watch to the `Receiver` in one API call, without a version
check, because a person's newest press should replace whatever volume
command is there. Routes and TV commands will keep the version check.
If someone releases a room during a hold, one more volume command can go
out before the watch delivers the release. The release will wait for
that command, read the `Receiver` again, and clear it.

A volume command changes the `Receiver`, and a pass sends nothing when a
device changed after it read it. So a held key could keep an input or
power press waiting until that press expired. While a pass has another
command to send, volume will wait, for at most five seconds, and then
send the newest level. The pass will also stop treating a new volume
request on the `PlayerControl` as a change to the room.

The API server ignores a `uid` in a merge patch of status, so the patch
can't name the `Receiver` it is for. Theater will stop sending as soon
as the watch reports that the `Receiver` is gone.

`status.zones` will gain `volumeMaxFixed`, which is true when the
reported maximum is a limit that doesn't move with the volume, as on a
WiiM. Theater will apply a reported maximum only when that field is
true. `spec.volume.max` on either object still applies.

## Set aside

- **Keep `Started` and stop newer commands from cancelling the send.**
  Each send would still wait for two or more API calls, so the spacing
  would follow the API server's latency.
- **Have Media ignore a change of ceiling.** A real change of provider
  or limit has to end a hold, and Media can't tell the two apart.
- **Drop `volumeMax` from Theater.** A WiiM's owner can set a lower
  limit on the amp, and Theater should respect it.

## What the tests showed

One test holds a key for 24 presses, 100 ms apart, with a delay on
every read and write of the `Receiver`. At 50 ms and at 150 ms, the old
code sent nothing until the hold ended. The new code sent a level in
every 100 ms window and wrote one result.

A simulation ran both operators against a real API server and a fake
Denon whose maximum moves with its level. With no API delay, the moving
maximum ended a hold from 57 to 23 at 39. With `equipment-operator`
fixed and Theater still sending from its pass, a 15 ms delay gave 28
changes for 29 presses, but a 50 ms delay still gave only three. That
result is why Theater's path is part of this plan. With that path, every
press reached the fake Denon at 0, 15, 30 and 50 ms, about 100 ms apart,
and no step was larger than 1.5 points.

Another test presses an input or power key during a hold. Before volume
waited for them, those presses landed only after the hold ended. With a
40 or 60 ms delay on each API call, they now land in under a second.

## Hardware check

The [first build](https://github.com/liken-sh/liken/commit/af2c395c1644a55dceed0d222b31bf9446043c62)
had Theater still sending from its pass. On the Denon, all 128 commands
from Theater were sent, and holds passed 45 in both directions. The
usual spacing was about 110 ms. The largest step was 3 points, after a
220 ms gap. The listener heard a large improvement and still noticed a
little skipping.

The [second build](https://github.com/liken-sh/liken/commit/205e9c979f472cd4cd0d794e1feb93c0b8764b4f)
added Theater's own path. All 61 commands from Theater were sent. The
median spacing was 101 ms, and the largest step was 2 points. One hold
went from 64 to 29.5, and the next went back up to 66.5. After a key
began to repeat, the longest gap was 156 ms. The listener called it
smooth.
