package main

import "fmt"

// Clients need to know that this generation accepts direct commands
// before issuing one. Reachable reports the device connection separately.
var directControl = verdict{ConditionTrue, reasonDirectControl, "The operator accepts direct commands"}

// An adapter can wake a TV that did not answer the last power read.
// Check each display's sender independently of the TV's power. A
// replacement adapter may already speak for the same display.
func televisionControl(bus *CECBus, live podLiveness, charge, reachable verdict) verdict {
	if charge.status != ConditionTrue {
		return charge
	}
	if bus == nil {
		return reachable
	}
	if bus.Spec.Mode != CECControl {
		return listenOnly
	}
	senders := make(map[string]bool)
	entries := reportedEntries(bus, live)
	for _, adapter := range bus.Spec.Adapters {
		entry := entries.current[adapter.Machine]
		if entry.Mode == CECControl && entry.LogicalAddress != nil && (entry.State == AdapterJoined || entry.State == AdapterScanned) {
			senders[adapter.Display] = true
		}
	}
	for _, adapter := range bus.Spec.Adapters {
		if !senders[adapter.Display] {
			return verdict{ConditionFalse, reasonNoSender, fmt.Sprintf("No adapter can send commands for Display %s on CECBus %s", adapter.Display, bus.Metadata.Name)}
		}
	}
	return directControl
}
