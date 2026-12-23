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

The leader reports `ControlReady=True` with reason `DirectControl`
for the generation it has observed. Clients check this separately
from reachability. A TV must be in charge and have a current CEC
sender for every configured display. A silent TV can still wake.

A TV client registers a display in `status.sources`. Before announcing
Active Source, verify that the source is ready and that `claim` or
`alternateClaim` has a surface with a nonempty region on that display.
A wake or show naming a display goes through the adapter
that announces its address. Keep API calls off the CEC reader.

A client can request main zone power, input and sound mode through
`Receiver.status.commands.route`. An edit to `spec.power` takes
precedence over an unfinished route. Keep the route separate from
the volume queue so a key press cannot replace an input change
while the receiver powers on.

A client can set the main zone's volume and mute through
`Receiver.status.commands.volume`. Keep only the latest request
in the queue so a held key cannot leave competing writes in flight.
Validate a new command before replacing a queued request.

Make no API call between taking a volume command off the queue and
sending it, or between the two halves of a level and mute pair. When
the API call takes as long as the key's repeat interval, every command
in a hold is replaced before it is sent. The Receiver watch puts
commands straight in the queue, because a pass can wait for a status
write and then for its own read. A separate goroutine records the
result once the commands pause. It writes no `Started`, so a restarted
operator relies on the baseline to skip the command it finds.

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
reading when the TV misses a reply. An outstanding `spec.power`
takes precedence over a command.

When someone selects the input of a registered display on the TV,
the node workload records a request for its client in the
`Television` status. The client's screen can then wake.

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

`theater-operator` decides when to wake the equipment in a room.
This operator owns the connections to the equipment and every
fact the equipment reports. `liken` publishes the adapter as a
device, and `display-operator` owns the `Display`.

## Finding things

- The protocol packages `cec/`, `denon/`, and `wiim/` each have an
  `AGENTS.md` with the protocol reference and the notes on real
  devices. It loads when you work in that directory. `upnp/` has
  none.
- Load the `receiver-drivers` skill under `.agents/skills` before you
  add a receiver setting or a receiver brand.
