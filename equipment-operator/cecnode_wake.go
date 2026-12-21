package main

// A streaming player on the same bus can claim Active Source for
// itself when the room wakes, and then the TV and the receiver show
// that player. After its own Active Source, the adapter listens for
// cecWakeGuard and sends Active Source again when another source
// claims the input. The guard and the limit on re-claims keep the
// adapter from fighting a person who switches the input on purpose. A
// claim that arrives after either one is left alone, and a route that
// a person changes through the TV or a switch ends the guard at once
// (cecnode_source.go).
//
// When a receiver is on the Display's path, the wake also sends the
// receiver System Audio Mode Request, once, after the guard
// (cecnode_systemaudio.go).

import (
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// The wake's bounds. cecWakeGuard is how long the adapter listens for
// another source's claim after its first Active Source, and
// cecWakeReclaims is how many times it sends Active Source again in
// that time. A claim often arrives together with other messages from
// the claiming device, so the adapter waits cecWakeSettle after a
// claim before it sends its own.
//
// A wake must have a picture within cecWakeFresh of the command.
// A later claim could take the input back after the room went dark.
//
// cecWakeGuard and cecWakeSettle are variables so that the tests on
// the kernel's vivid driver, which run on the real clock, can shorten
// them.
var (
	cecWakeGuard  = 30 * time.Second
	cecWakeSettle = 2 * time.Second
)

const (
	cecWakeReclaims = 2
	cecWakeFresh    = 2 * time.Minute
)

// For cecBootGrace after a wake's first Active Source, claimSource does
// not treat a Set Stream Path from the TV as a person's choice. A TV
// that has just come on can switch inputs by itself, or for a streaming
// player that woke with it, and it sends the same message that its
// source menu sends. A person cannot open that menu and pick an input
// this soon after the TV comes on.
const cecBootGrace = 10 * time.Second

// wakeJob is a wake in progress.
type wakeJob struct {
	current func(firstClaim time.Time) bool
	// others maps the physical address of each other adapter on the bus
	// to its machine. An Active Source from one of them is a later wake
	// on the same bus, and it ends this wake's guard.
	others map[cec.PhysicalAddress]string
}

// othersOf maps the physical address that each other adapter on the
// bus announces to its machine, using the current entries.
func othersOf(bus *CECBus, machine string, live podLiveness) map[cec.PhysicalAddress]string {
	others := map[cec.PhysicalAddress]string{}
	for other, entry := range reportedEntries(bus, live).current {
		if address, err := cec.ParsePhysicalAddress(entry.PhysicalAddress); err == nil && other != machine {
			others[address] = other
		}
	}
	return others
}

// speaksFor reports whether this adapter speaks for a Display on the
// bus, and returns the logical and physical address it sends from. The
// first adapter in spec.adapters that lists the Display and is in
// Control with a logical address speaks for it. The wake's Active
// Source must come from that adapter, because Active Source carries
// its sender's physical address, and that adapter announces the
// Display's. Image View On goes out from the same adapter, because CEC
// One Touch Play is one source that sends Image View On and then
// Active Source.
func (n *cecNode) speaksFor(bus *CECBus, display string) (cec.LogicalAddress, cec.PhysicalAddress, bool) {
	return n.speaksWithPods(bus, display, n.liveness())
}

func (n *cecNode) speaksWithPods(bus *CECBus, display string, pods podLiveness) (cec.LogicalAddress, cec.PhysicalAddress, bool) {
	n.mutex.Lock()
	control := n.applied.mode == CECControl
	logical := n.entry.LogicalAddress
	announced := n.entry.PhysicalAddress
	n.mutex.Unlock()
	physical, err := cec.ParsePhysicalAddress(announced)
	if !control || logical == nil || err != nil {
		return 0, 0, false
	}
	entries := reportedEntries(bus, pods)
	for _, adapter := range bus.Spec.Adapters {
		if adapter.Display != display {
			continue
		}
		if adapter.Machine == n.machine {
			return cec.LogicalAddress(*logical), physical, true
		}
		if other, current := entries.current[adapter.Machine]; current && other.Mode == CECControl && other.LogicalAddress != nil {
			return 0, 0, false
		}
	}
	return 0, 0, false
}
