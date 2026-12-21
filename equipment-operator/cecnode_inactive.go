package main

// HDMI-CEC 1.3a, CEC 13.2.2: a source with no video to show may send the
// TV Inactive Source with its own physical address, and the TV then
// switches to another source or to its tuner. Without it, a TV that is
// still switched to a Display with no picture shows black until a person
// picks another input.
//
// The adapter sends Inactive Source only while the route, the physical
// address that the TV last switched to, leads to the Display. It sends
// it on loss of readiness, unless the same update requested Standby.
// Losing the adapter pod alone says nothing about the picture.

import (
	"fmt"
	"os"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// withdraw sends Inactive Source for physical when the route leads to
// it, and then clears the route, so the adapter does not answer a
// Request Active Source for a Display with no picture. why starts the
// log line. withdraw returns an error only when the adapter is gone,
// and logs any other send failure.
func (n *cecNode) withdraw(own cec.LogicalAddress, physical cec.PhysicalAddress, why string) error {
	n.mutex.Lock()
	route := n.route
	n.mutex.Unlock()
	if !route.known || !route.leadsTo(physical) {
		return nil
	}
	if _, err := n.device.Transmit(cec.InactiveSource(own, physical), 0, 0); err != nil {
		if cec.IsGone(err) {
			return err
		}
		fmt.Fprintf(os.Stderr, "%s; the adapter on %s did not send Inactive Source for %s: %v\n", why, n.machine, physical, err)
		return nil
	}
	n.mutex.Lock()
	n.route = routeState{address: cec.InvalidPhysicalAddress, known: true, by: cec.OpInactiveSource, words: "Inactive Source for " + physical.String()}
	n.mutex.Unlock()
	fmt.Fprintf(n.log, "%s; the adapter on %s sent Inactive Source for %s to the TV, because the route still led to the Display\n", why, n.machine, physical)
	return nil
}
