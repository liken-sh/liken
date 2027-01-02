# 55, The programs of a player in Rust

Proposed on 2027-01-02. The three programs and their crates are built, and what only hardware
shows is open (see [Proof](#proof)). This is the part of `media-operator` in [root plan
112](../../plans/112-go-for-the-operators-and-rust-for-their-programs.md), and it designs the crates
`mqtt-client`, `evdev`, and `progress-clock`, which other components use too.

## The problem

`player` starts mpv, `remote` reads a controller, and `command` sits between mpv and the bus. All
three are modes of the Go sidecar, and none of them calls the Kubernetes API. The idle screen, the
display, and the media browser beside them are in Rust, so the client of the bus, the order of
positions, and the rule for the track of subtitles exist in both languages.

**The Rust client of the bus also has a fault.** Three tests against `media-screen` reproduced it on
2027-01-02:

- A request that is made during an outage of the broker goes out after it, before the subscriptions.
- A request that is made before the first session goes out late in the same way.
- After an outage in which a client published 64 messages, it sends no SUBSCRIBE. It hears nothing
  for that whole session.

The cause is the queue of `rumqttc`, which nothing empties while there is no session. The same queue
saves a mark that somebody makes during an outage, so both have to change in one commit.

## `mqtt-client`

The crate takes the address, the TLS, and the log of the connection from `media-screen`, which keeps
the rules of a screen. A message goes out in one of three ways:

| Call | While the bus is away | After it's back | For |
| --- | --- | --- | --- |
| `event` | Refused, and the caller logs it | Never sent | Key presses, a change of focus, a request to play |
| `state` | The last one of each topic is kept | Sent again after each connection | Availability, the report of a player, the request for the panel |
| `record` | Each one is kept, in order | Sent until the broker confirms it | Marks, recommendations, the end of a film, clears |

- **A key press during an outage is lost, and only the log says so.** A press that acts half a
  minute later is worse than one that does nothing.
- `event` and `state` use QoS 0, and a `state` is retained. `record` uses QoS 1. Its caller says
  whether the broker retains it, because `library-operator` sends past plays once and not retained.
- **The receipt of a `record`** says that the broker has it. It doesn't say that a recorder wrote a
  row.
- **The list of records has a limit.** When it's full, `record` waits and drops nothing.
- A `record` takes the place of a `state` on the same topic, so an old report can't follow the end
  of a film.
- `forget` ends the repeats of a `state`. A program with a topic for each `Play` would otherwise
  keep every one.
- The last will is set at the connection. `close` waits for the receipts up to a limit, and then
  disconnects.
- A program can read one retained message and learn that there is none. The workers of
  `library-operator` need it.

**Only the loop of the session gives requests to `rumqttc`.** On a connection, it subscribes, sends
the states and then the records, and only then accepts events. When a session ends, it refuses
events first and then empties the queue, because a publish can come in between. It matches a
confirmation to its record by the packet's id.

## The programs

| Crate | What it has |
| --- | --- |
| `media-operator/player/` | The arguments of mpv, the timeline of an album, and the `exec` |
| `media-operator/sidecar/` | One program with the modes `remote` and `command` |
| `media-operator/mpv-ipc/` | The messages of mpv's socket, for `command` and the display |
| `evdev/` | The two ioctls, the node, and the raw record of an event. It has the `unsafe` code for input devices |
| `progress-clock/` | The version of a position and the clock that makes one |

- **`remote` and `command` are one program.** Two would each have a copy of TLS and the runtime,
  about 4 MB, and the machine of a screen often runs both.
- **The choice of devices stays with each program.** `evdev` reads them. `remote` has the axes of a
  gamepad, and `control` of `recording-operator` has the shift keys of a keyboard.
- **The rule for the track of subtitles moves to `media-screen`,** which has the names of the tracks
  already.
- **The table of key names stays in both languages,** because the operator checks a `Keymap` with
  it. One generator writes both files, and CI fails when they differ.

The sidecar gets an image of its own, a static program on `scratch`. The image of the player loses
its Go stage, and the operator's image loses the second binary. On 2027-01-02 the sidecar's image
was 53.9 MB, and a static program with the same client of the bus was 4.9 MB.

## What doesn't change

- **The JSON of a player's report and of a key press.** A pod that plays a film stays when the
  operator is replaced, so an older sidecar can talk to a newer operator.
- **The format of a position's version.** The rows of the progress store have it.
- **A position every second.**
- **`next.request` and the blocks of the presentation** pass through byte for byte, also with fields
  that the sidecar doesn't know.
- **The order at the end of a film:** the position freezes, the end goes out, and mpv quits half a
  second later, because the compositor fades a live surface in that time.
- **A held key ends** when its device goes away, and after 30 seconds in any case.

One thing gets better. An end that falls into an outage of the broker is lost today. As a `record`
it goes out when the broker is back within the grace period of the pod.

## Traps

- mpv sends null for a property with no value. Read as zero, it would save position 0.
- mpv needs the default handling of signals after the `exec`, and Rust ignores `SIGPIPE` from its
  start.
- `remote` has to work before the operator's table of keys arrives, so the base table is in the
  program.
- Another library reads the tags of an album, so the title of a chapter can differ for some files.

## What stays in Go

The keys for volume, focus, and power stay in the operator, because each one ends in a write to an
object and reads watches of others. So does the report of a `Play`, which is its status.

## Proof

- The three tests of the fault pass. A mark that is made during an outage arrives once the broker is
  back. Other tests have a broker that never confirms, a thousand records, and a certificate that
  changes between two sessions.
- `player` gives the same arguments and the same timeline as the Go program for each recorded case.
- `remote` gives the same messages at the same times for recorded events.
- `command` plays recorded lines of mpv and the bus. The cases have every way in which a film ends,
  each also with a seek in the last second before it, a restart in the middle, and a broker that is
  away at the end.
- The Go and the Rust sidecar run side by side with a real mpv and the same presses, and their
  reports are compared.

Only hardware shows a controller that sleeps and wakes, the keys of a TV's remote, the fade at the
end, a certificate that renews during a film, and mpv with VA-API after the new `exec`.

## What we set aside

- **The crate for the bus inside `mqtt-operator/`.** Each change to it would release that operator.
- **Keeping every request and sending it late.** That's the fault above.
- **Pictures of people in a pod of their own.** `people-operator` decodes pictures from any address,
  in the process that has the cluster's token. Moving that away is worth it for safety, and it needs
  a plan of its own.
