package main

// The command adapter reads TV power into the directory and reports it in the
// CECBus, and the Deployment copies it to the Television. Between reads,
// cec.Directory updates the power from the messages that the TV and the
// other devices send, so no timer queries the TV. cecnode_power.go
// applies spec.power.

import (
	"fmt"
	"os"
	"slices"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// readPower reads the TV's power into the directory. Marking the entry
// dirty starts a pass, so readPower marks it only when the directory
// changes. Removal of the adapter ends the node workload. For any
// other error, log the failure and return PowerUnknown.
func (n *cecNode) readPower(own cec.LogicalAddress) (cec.PowerStatus, error) {
	before := n.directory.Peers()
	power, err := cec.ReadPower(n.device, n.directory, own, cec.AddressTV)
	if err != nil && cec.IsGone(err) {
		n.fail(err)
		return cec.PowerUnknown, err
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the power of the TV through the adapter on %s: %v\n", n.machine, err)
	}
	if !slices.Equal(before, n.directory.Peers()) {
		n.markDirty()
	}
	return power, nil
}

// commands returns whether this adapter sends the bus's commands, and
// the logical address it sends them from. The sender is the first
// adapter in spec.adapters that is in Control mode and has a logical
// address, so the TV receives each command once. This adapter's own
// state is read from memory, which is newer than its entry. Another
// adapter counts only while its entry is current.
func (n *cecNode) commands(bus *CECBus) (cec.LogicalAddress, bool) {
	var pods podLiveness
	if len(bus.Spec.Adapters) > 0 && bus.Spec.Adapters[0].Machine != n.machine && bus.Spec.Mode == CECControl {
		pods = n.liveness()
	}
	return n.commandsWithPods(bus, pods)
}

func (n *cecNode) commandsWithPods(bus *CECBus, pods podLiveness) (cec.LogicalAddress, bool) {
	n.mutex.Lock()
	control := n.applied.mode == CECControl
	logical := n.entry.LogicalAddress
	n.mutex.Unlock()
	if !control || logical == nil {
		return 0, false
	}
	entries := reportedEntries(bus, pods)
	for _, adapter := range bus.Spec.Adapters {
		if adapter.Machine == n.machine {
			return cec.LogicalAddress(*logical), true
		}
		if other, current := entries.current[adapter.Machine]; current && other.Mode == CECControl && other.LogicalAddress != nil {
			return 0, false
		}
	}
	return 0, false
}

// postTelevision posts the Event for a condition that the node workload
// wrote on a Television, when the condition is new or its status or
// reason changed. Call it only after the API server accepted the write.
func (n *cecNode) postTelevision(television *Television, written Condition) {
	postTransitions(n.recorder, reference("Television", television.Metadata), television.Status.Conditions, []Condition{written})
}
