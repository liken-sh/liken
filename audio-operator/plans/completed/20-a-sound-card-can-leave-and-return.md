# 20, A sound card can leave and return

Proposed and built on 2026-12-29.

The built operator passed a drill on `liken-1` on 2026-12-29. A drill with a
card that somebody pulls out by hand hasn't been run.

## The problem

In a home cluster, a USB sound card with running streams left the USB bus. It
returned 6 seconds later on the same port, with the same ALSA card number.
PipeWire 1.6.12 kept the PCM device of the old card open, and tried to recover
it on every cycle. That took a full CPU core and wrote about 2.8 million log
lines a minute, until somebody deleted the pod.

Nothing reported it. PipeWire's graph kept showing the nodes as `running`. The
operator ran no pass in the 6 seconds, so the `Sink` and the `Source` stayed
`Connected` and `Ready`.

PipeWire has a fix, in commit `4dfae311` on `master` and `fa192b51` on the 1.6
branch, "alsa: stop processing a disconnected PCM". No release has it on
2026-12-29. [PipeWire issue 5568](https://gitlab.freedesktop.org/pipewire/pipewire/-/issues/5568)
describes the loop. The fix ends the loop, but the device then stays unused
until something opens it again. So the operator has work to do with the fix
too.

The operator's own reader of the card's control device should have ended with
an error when the card left, and it logged nothing. It added its descriptor to
the Go runtime's `epoll` instance before it subscribed to the card's events.
Until a reader subscribes, the kernel's `snd_ctl_poll` returns before
`poll_wait`, so nothing ever woke the reader. So a knob, a jack, or a monitor
started no pass either, and the operator saw the change on the next pass that
something else started.

## The design

**The kernel's uevents wake a pass.** The operator opens a uevent socket
before it first reads the cards, as `display-operator` does. Each device of
the `sound` subsystem that arrives or leaves requests a pass, and so do lost
datagrams.

**`Suspend` closes a dead device.** When a card leaves, the operator sends the
command `Suspend` to each PipeWire node of that card at once, without the
settle window. PipeWire closes the device, and the loop ends. A node with a
linked stream then tries to open the card, fails, and reports the state
`error`.

**A second `Suspend` opens the new card.** When a card with the same number
returns, the pass that follows sends `Suspend` again, and PipeWire opens the
new device for the streams that are still linked. That pass waits for the
settle window, and for the card's control device, which the kernel makes last.

**Each pass compares the instance of the device.** The operator remembers the
inode number of each PCM device's directory in sysfs, and the pass sends
`Suspend` when the number differs. So it finds a card that left and returned
between two passes, or whose uevents were lost. The USB device number isn't
enough: it stays the same when a device is deauthorized and authorized, and
when a driver is unbound and bound, and both create a new ALSA card.

**A short visit counts too.** A card can return and leave again before the
settled pass, and the session manager can open the new device in that time. So
when a device of a card arrives, or datagrams are lost, the operator marks the
nodes whose card it last saw away, and a marked node gets a `Suspend` whatever
sysfs shows next. The mark comes from the event, because the card can be gone
again when the operator reads sysfs. A card that is away when the operator
starts gets the same mark.

**A burst of events is one step.** The loop takes every queued event, reads the
graph once, and sends each `Suspend` once. If PipeWire doesn't respond, the
loop then waits once and not once for each device of the card.

**A failed command is sent again.** The operator remembers the new instance
only after the command succeeds, and requests another pass 2 seconds after a
failure. `pw-cli` exits 0 for a node that doesn't exist, so the operator reads
its output for the error.

**The status needed no change.** The pass that runs while the card is gone
already sets `Connected` to `False` with `EndpointAbsent`, and `Ready` to
`False` with `NoNode`. Only the pass was missing.

**The control reader subscribes first.** The descriptor enters the runtime's
poller after the subscription.

## What was rejected

* **Restarting PipeWire.** It opens the new card, but it stops every output of
  the machine.
* **Waiting for a PipeWire release.** With the upstream fix, the returned card
  stays silent until something opens it.
* **Only the second `Suspend`.** The loop would run for as long as the card is
  away.
* **Reading the state of the node.** PipeWire reports `running` for a node
  whose card is gone.

## What the drills showed

On `liken-1`, with PipeWire 1.6.12, a one-channel USB adapter, and `pw-record`
linked to its source. The card left and returned by a write of 0 and then 1 to
the USB device's `authorized` file in sysfs. The `Suspend` was sent by hand:

| Case | Result |
|---|---|
| No `Suspend`, card away for 6 seconds | 12 seconds after the return, the loop wrote 795 lines in 5 seconds, and the node read `running` |
| `Suspend` after the return | No more lines, and the same recorder read from the new card |
| `Suspend` while the card was away | The loop stopped at once, and the node went to `error`. About 5 seconds after the return, the session manager opened the card again. A second `Suspend` made a gap of a few milliseconds |

The same drill ran on the operator with this change, and nobody sent a
command by hand:

| Case | Result |
|---|---|
| Away for 6 seconds, then back | 6 lines in total, and the same recorder read from the new card |
| Off and on with no wait | The same |
| Off, on, and off again within 1.5 seconds | 6 lines in total, and the `Source` read `Connected=False` and `Ready=False` |
| Back after that | No lines, the same recorder read from the new card, and the `Source` was `Ready` again |

PipeWire and the operator ran without a restart through all four cases.

In a virtual machine, with PipeWire 1.6.12, an emulated USB card, and a stream
linked to it and to a second card, the operator's own loop sent the commands.
It passed for a card that was away for 4 seconds, for 0.3 seconds, and for a
deauthorize and authorize with no wait between them. Each time the stream
continued on the new card, and the second card played on without an
interruption. PipeWire kept its process id in the runs of 4 and 0.3 seconds,
which are the ones that checked it. The emulated card has no capture side.
This drill ran before the marks for a short visit were added.

## What this doesn't cover

* **A card that returns with another number.** Its nodes would need another
  name or another declaration.
* **A card that was replaced before the operator started.** Nothing records
  which instance PipeWire opened, so the operator can't see the difference.
  It does suspend the nodes of a card that is away when it starts, also if
  the card is back by the first pass.
* **Another card that takes the number.** The operator sends the same
  `Suspend`, and PipeWire opens that card under the old node names.
