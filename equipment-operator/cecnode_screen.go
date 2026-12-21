package main

// A source receives requests through Television.status.requests.
//
// A Set Stream Path for the Display's address requests a wake. The TV
// sends it when a person selects an input in the TV's source
// menu. HDMI-CEC 1.3a, CEC 13.2.2, says the
// device at that address leaves standby and broadcasts Active Source
// once it has stable video. The Display has no picture until the screen
// wakes, so the adapter sends Active Source in the wake that follows
// (cecnode_source.go).
//
// A Standby while the source is ready requests sleep. CEC 13.3.2 lets
// a device ignore Standby, but a screen left awake while the TV is in
// standby keeps the receiver on with nobody watching.

import (
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// streamPathRequest records a Set Stream Path from the TV for the Display
// of a sleeping source, and the time the adapter received it.
type streamPathRequest struct {
	uid      string
	choice   uint64
	display  string
	physical cec.PhysicalAddress
	at       time.Time
}

func (n *cecNode) recordStreamPath(room *displaySource) {
	n.mutex.Lock()
	if n.asleep == nil || *n.asleep != *room {
		n.mutex.Unlock()
		return
	}
	n.streamPath = &streamPathRequest{uid: room.uid, physical: room.physical, at: n.now(), choice: n.choice, display: room.display}
	n.mutex.Unlock()
	n.queueRequest(room, screenWake)
}

// consumeStreamPath reports whether the wake about to claim the input follows
// the TV's own selection of the Display, and clears the record. When it
// returns true, claimSource sends Active Source without Image View On.
// The selection counts only while the bus route still leads to the
// Display and for cecWakeFresh after it arrived. Later than that, a
// person may have turned the TV off with its own remote, and the adapter
// may have received no message about it, so the wake sends Image View On
// as well.
func (n *cecNode) consumeStreamPath(physical cec.PhysicalAddress) bool {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	request := n.streamPath
	n.streamPath = nil
	return request != nil && request.physical == physical && n.route.address == physical && n.now().Sub(request.at) <= cecWakeFresh
}

// streamPathPending reports whether the TV selected the Display and the
// screen has not woken yet. ownPower reports that time as In transition
// Standby to On.
func (n *cecNode) streamPathPending() bool {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	return n.streamPath != nil && n.route.address == n.streamPath.physical && n.now().Sub(n.streamPath.at) <= cecWakeFresh
}

// ownPower is the power status that the adapter sends in Report Power
// Status (HDMI-CEC 1.3a, CEC 13.14). The machine never sleeps, but a TV
// that queries its sources, for example to build its source list, treats
// a source that reports On as one with a picture to show. So the adapter
// reports On only while the Display has a picture.
func (n *cecNode) ownPower() cec.PowerStatus {
	n.mutex.Lock()
	awake := n.awake != nil
	n.mutex.Unlock()
	switch {
	case awake:
		return cec.PowerOn
	case n.streamPathPending():
		return cec.PowerToOn
	}
	return cec.PowerStandby
}

// sleepOnStandby requests a screen sleep when a Standby arrives while
// the source is ready. It acts on a Standby from the TV that is
// broadcast or addressed to this adapter. From any other device it acts
// only on a broadcast Standby, because a broadcast Standby puts the
// whole system in standby (CEC 13.3.2).
func (n *cecNode) sleepOnStandby(message cec.Message, own cec.LogicalAddress) {
	opcode, _ := message.Opcode()
	if opcode != cec.OpStandby || message.IsPoll() || message.From == own {
		return
	}
	reaches := message.IsBroadcast() || (message.To == own && message.From == cec.AddressTV)
	n.mutex.Lock()
	room := n.awake
	n.mutex.Unlock()
	if !reaches || room == nil {
		return
	}
	n.queueRequest(room, screenSleep)
}
