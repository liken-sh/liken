# Working on equipment-operator

`equipment-operator` is a Go Kubernetes operator. `README.md` says
what it is for and describes its kinds.

## How it runs

The image contains two builds of the program. The node build is
compiled with the build tag `node`. Each workload runs one of them.

- **The `Deployment`** runs on the host network. It has to, because a
  pod on the overlay network gets no reply to an mDNS or SSDP search.
  Only one copy is active at a time, under a Lease. It keeps a
  connection open to each receiver in the receiver's own protocol,
  such as TCP to a Denon or HTTPS with UPnP events to a WiiM. It
  writes the `Receiver` status. It also writes the rest of the
  `CECBus` status and the `Television` status, which it works out
  from the adapters' reports, the `Display` objects, and the
  `Receiver` objects.
- **The `cec` `DaemonSet`** runs a pod on each node, and that pod claims
  the node's USB-CEC adapter. When no `CECBus` names the pod's machine,
  the pod creates one in `Listen` mode. The pod has the adapter open and
  sends every CEC message. It writes its adapter's report into the
  `CECBus` status. It writes the result of each command it sends into
  the `Television` status.

A device in `Hold` reports observations and adopts staged state
without sending commands. A change of control mode must drain the
old writer before acknowledging the new generation. On a TV, the
Deployment waits for each adapter's current pod and bus generation.
In `Direct`, ignore player sessions. The default is `Legacy`.

A TV client registers a display in `status.sources`. Verify its
claim has a surface with a nonempty region before announcing Active
Source. A wake or show naming a display goes through the adapter
that announces its address. Keep API calls off the CEC reader.

A client can request main zone power, input and sound mode through
`Receiver.status.commands.route`. A session can switch inputs even
after the screen goes to sleep, so in `Legacy` reject a direct route while either
`status.session` or `spec.session` is present. A new session or an edit
to `spec.power` takes precedence over an unfinished route. Keep the
route separate from the volume queue so a key press cannot replace an
input change while the receiver powers on.

A client can set the main zone's volume and mute through
`Receiver.status.commands.volume` with or without a session. Direct
volume commands and session volume requests share one queue so a held
key cannot leave competing writes in flight. A direct volume command
that fails validation on arrival leaves a queued session request in
place.

`Sent` in `status.results.volume` means the driver accepted the
request. The Denon driver queues the command. The WiiM driver records
the value the amp accepted in `status.zones.main` before reading it
back. For a direct request that sets a level and unmutes, the driver
must show the requested level before the operator asks it to unmute.
For a level change paired with mute, confirm mute first so a higher
level cannot play aloud before mute takes effect.

A direct `Television.status.commands.power` request goes to the
command adapter. Even a read replaces the previous request. Keep its
result separate from `status.power`, which can still show an earlier
reading when the TV misses a reply. A session in `Legacy` or an outstanding
`spec.power` takes precedence over direct control.

A request from a `Player` goes through the workloads in this order:

1. `media-operator` writes the `Player`'s session and each key press
   into the `Receiver`'s status.
2. The `Deployment` sends the key presses to the receiver. It copies
   the session to the `Television` that shows the session's `Display`.
3. The node workload whose adapter announces that `Display` wakes the
   TV or puts it in standby.

In the other direction, when a person selects the machine's input on
the TV, the node workload writes a request into the `Television`
status. `media-operator` then passes it on to the `Player`'s screen.

Both workloads use each `Display`'s physical address.
`display-operator` reads that address from the monitor's EDID.

## Design

The operator acts on each request once and reports the equipment's
response. It leaves later changes alone, including when someone
selects another input or turns the TV off with its remote. After a
restart, the operator leaves the equipment in the state it finds.

A receiver counts as reachable only when it replied recently. A
router reboot can leave a socket half open, and that socket still
accepts writes but delivers nothing.

The CEC workload scans the bus once when its adapter joins. After
that, it follows the messages it receives. It does not scan on a
timer, because a TV switched its own input while an adapter scanned
the bus on a timer.

`media-operator` owns the `Player`, its remote, and the message bus.
It decides when to wake the equipment in a room. This operator does
not connect to the message bus. It owns the connections to the
equipment and every fact that the equipment reports. `liken`
publishes the adapter as a device, and `display-operator` owns the
`Display`.

## Finding things

- The protocol packages `cec/`, `denon/`, and `wiim/` each have an
  `AGENTS.md` with the protocol reference and the notes on real
  devices. It loads when you work in that directory. `upnp/` has
  none.
- Load the `receiver-drivers` skill under `.agents/skills` before you
  add a receiver setting or a receiver brand.
