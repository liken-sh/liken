# The operator serves one adapter

Open problem. The operator claims one Bluetooth adapter, runs one
bluetoothd, and runs as a `DaemonSet`, one pod per node. On a node
with two adapters, the operator uses one adapter address to store
bonds and filter input devices.

## Why one adapter

bluetoothd can manage several adapters at once, so the limit is not in
BlueZ. It is in this operator. Two parts of it are written for one adapter:

* The bond store serves one adapter. Each bond has its own `Secret`,
  labelled with its adapter's address, as
  [plan 04](../completed/04-an-api-for-pairing.md) states. But
  `bondStore` in `bondstore.go` holds one adapter's address for the
  life of the process, and reads and writes only the tree of that
  adapter.
* `onOperatorAdapter` in `discovery.go` checks the adapter address in
  each HID device's `HID_PHYS`. It accepts a device when that field is
  missing or cannot be parsed, or when the operator has no adapter
  address yet. Otherwise the addresses must match.

A second adapter therefore needs a bond store for each adapter, a
second discovery scope, and a second set of published controllers.
The current code writes none of them.

## What breaks on a two-adapter node

The claim takes one adapter, and nothing in the claim chooses which.
The scheduler picks. If BlueZ exposes both adapters,
`adapterAddressFrom` in `bluez.go` picks the lowest object path,
while `controllersFrom` reads paired devices across the whole tree.
So the operator can publish a controller from the other adapter.
When the relay has no input nodes for it, `sliceDevices` in
`devices.go` adds a `NoSchedule` taint. A pod that needs that
controller and does not tolerate the taint stays `Pending`.

## Why the audio operator's approach does not apply directly

The audio operator serves every sound card on its node with
`allocationMode: All`, because one PipeWire serves every ALSA card and
its code already keys every output by card. bluetoothd could span
adapters the same way. But here `allocationMode: All` also requires a
bond store and a discovery scope for each adapter, and that work needs
a design, not only an edit to the claim.

## What is not measured

No `liken` machine has two Bluetooth adapters today. liken-1 has one.
So nobody has measured the cost of this limit, and any design for two
adapters is a guess until a two-adapter machine runs the operator.
