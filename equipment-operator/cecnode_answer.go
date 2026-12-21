package main

// The adapter for a ready Display answers Request Active Source and a
// Set Stream Path for that Display with Active Source (HDMI-CEC 1.3a,
// CEC 13.2.2).
//
// A TV that leaves standby, and a receiver that wakes with it,
// broadcast Request Active Source. When no device answers, the TV
// switches to its home screen or to a source of its own choice. The TV
// can ignore the wake's own Active Source while it boots, so this
// answer can restore the picture. The TV broadcasts Set Stream Path
// when someone chooses an input. If that source has no picture yet,
// the adapter asks it to wake (cecnode_screen.go).
//
// A source can stay ready while someone watches another input. So
// the adapter does not answer a Request Active Source after the route
// moved away from the Display, because the source that the route leads
// to is the active source, and an answer would take the input from it.
// cec-compliance from v4l-utils tests the same rule: its
// routing_control_req_active_source test sends Active Source and then
// fails a device that answers its Request Active Source
// (https://git.linuxtv.org/v4l-utils.git/tree/utils/cec-compliance/cec-test.cpp).
// A wake can answer before the first Active Source (allowWakeReply).
//
// The answer is Active Source alone. CEC 13.1.2 says a device sends
// Image View On only when its output needs the screen. A receiver that
// wakes for sound sends Request Active Source while the TV can be off,
// and Image View On would turn on a TV that a person turned off. A TV
// that sends Set Stream Path is already on. The adapter sends Image View
// On only when it claims the input for a person (checkedClaim).

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// routeState is where the last routing message on the bus sent the
// TV's picture. known is false until the adapter receives one. After
// that, cec.InvalidPhysicalAddress means that no source is active, as
// after a Standby. by is the opcode of that message, and words
// describes it for the wake's log line.
//
// chosen is true when a person moved the route. It ends a wake's guard
// instead of letting the guard claim the input back (guardMove in
// cecnode_source.go). These messages set it:
//   - a Routing Change, which a switch broadcasts when a person
//     switches it by hand
//   - a Set Stream Path from the TV, which it broadcasts when a person
//     picks a source in its menu
//   - a Standby, because claiming the input again would turn on a TV
//     that a person turned off
//   - the TV's Active Source for 0.0.0.0, its own tuner or apps, which
//     noteSource records
//
// An Active Source from a source device does not set chosen, because a
// streaming player sends one by itself when the room wakes. A Routing
// Information does not either. CEC 13.2.2 says a switch sends it when
// it answers a Routing Change or leaves standby, and it reports the
// switch's current route, which can be from before the room woke.
type routeState struct {
	address cec.PhysicalAddress
	known   bool
	chosen  bool
	by      cec.Opcode
	words   string
	at      time.Time
	// Replacing the route, including with our own Active Source,
	// ends permission to answer for a wake before its first claim.
	wake *wakeReply
}

// A receiver or TV can ask for the source before the TV reports On.
// The power worker checks the command and adapter with the API server.
// The reader can then answer for a ready picture without another read.
type wakeReply struct {
	ctx   context.Context
	owner powerOwner
}

func (w *wakeReply) matches(room *displaySource, watch uint64) bool {
	return w != nil && w.ctx.Err() == nil && w.owner.watch == watch &&
		w.owner.television == room.uid && w.owner.display == room.display && w.owner.physical == room.physical
}

func (n *cecNode) allowWakeReply(ctx context.Context, owner powerOwner, choice uint64) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	// A fresh adapter has heard no route. After Standby or Inactive
	// Source, answer only if we held the input before it went dark.
	unknown := !n.route.known && n.source == cec.InvalidPhysicalAddress
	ended := n.route.by == cec.OpStandby || n.route.by == cec.OpInactiveSource
	if n.choice == choice && (unknown || ended && n.source == owner.physical) {
		n.route.wake = &wakeReply{ctx: ctx, owner: owner}
	}
}

func (n *cecNode) endWakeReply() {
	n.mutex.Lock()
	n.route.wake = nil
	n.mutex.Unlock()
}

// leadsTo reports whether the route is physical or the address of a
// switch above it. 0.0.0.0 is the TV's own tuner or apps, and leads to
// no source.
func (r routeState) leadsTo(physical cec.PhysicalAddress) bool {
	return r.address == physical || (r.address != 0 && r.address != cec.InvalidPhysicalAddress && r.address.Above(physical))
}

// followRoute moves the route on a Routing Change, a Routing
// Information, a Set Stream Path, or a Standby. CEC 13.2.2 says that a
// device a switch deselects is no longer the active source, so the
// route follows these messages and not only Active Source, which
// noteSource handles. A Standby clears the route only when it is
// broadcast or sent to the TV or to this adapter.
func (n *cecNode) followRoute(message cec.Message, own cec.LogicalAddress) {
	opcode, _ := message.Opcode()
	operands := message.Operands()
	at := func(offset int) (cec.PhysicalAddress, bool) {
		if len(operands) < offset+2 {
			return cec.InvalidPhysicalAddress, false
		}
		return cec.PhysicalAddress(operands[offset])<<8 | cec.PhysicalAddress(operands[offset+1]), true
	}
	var address cec.PhysicalAddress
	var read bool
	switch {
	case message.IsPoll():
		return
	case opcode == cec.OpRoutingChange:
		address, read = at(2)
	case opcode == cec.OpRoutingInformation || opcode == cec.OpSetStreamPath:
		address, read = at(0)
	case opcode == cec.OpStandby:
		reaches := message.IsBroadcast() || message.To == cec.AddressTV || message.To == own
		address, read = cec.InvalidPhysicalAddress, reaches
	}
	if !read {
		return
	}
	words, _ := cec.Describe(message)
	chosen := opcode == cec.OpRoutingChange || opcode == cec.OpStandby || (opcode == cec.OpSetStreamPath && message.From == cec.AddressTV)
	n.mutex.Lock()
	n.route = routeState{address: address, known: true, chosen: chosen, by: opcode, words: words, at: time.Now()}
	// A TV booting into a player's input must not undo Standby or a
	// receiver switch while the guard waits to reclaim. Selecting our
	// display again is still a choice to return to it.
	if chosen && (!n.route.startupPath(n.firstClaim) || n.route.leadsTo(n.guarded)) {
		n.choice++
		n.lastChoice = n.route
	}
	n.mutex.Unlock()
	sendWake(n.sources)
}

// A displaySource records the claims registered for one display on a TV.
type displaySource struct {
	source     TelevisionSource
	uid        string
	television string
	display    string
	physical   cec.PhysicalAddress
}

// answerRouting answers a broadcast Request Active Source or Set Stream
// Path from another device. from is the sender, for the log line, and
// own is the logical address that the adapter claimed in Control mode.
func (n *cecNode) answerRouting(message cec.Message, from cec.Peer, own cec.LogicalAddress) {
	opcode, _ := message.Opcode()
	requests := opcode == cec.OpRequestActiveSource || opcode == cec.OpSetStreamPath
	if !requests || !message.IsBroadcast() || message.From == own {
		return
	}
	n.mutex.Lock()
	room, asleep, route, source := n.awake, n.asleep, n.route, n.source
	n.mutex.Unlock()
	words, _ := cec.Describe(message)
	received := fmt.Sprintf("%s broadcast %s", heardSender(from), words)
	if opcode == cec.OpSetStreamPath {
		operands := message.Operands()
		if len(operands) < 2 {
			return
		}
		requested := cec.PhysicalAddress(operands[0])<<8 | cec.PhysicalAddress(operands[1])
		switch {
		case room != nil && requested == room.physical:
			n.answer(fmt.Sprintf("Television %s: %s", room.television, received), own, room)
		case room == nil && asleep != nil && requested == asleep.physical:
			n.recordStreamPath(asleep)
		}
		return
	}
	if room == nil {
		return
	}
	waking := route.wake.matches(room, n.powerWatch.Load())
	if !waking && (!route.known || source != room.physical) {
		return
	}
	prefix := fmt.Sprintf("Television %s: %s", room.television, received)
	if !waking && !route.leadsTo(room.physical) {
		reason := fmt.Sprintf("the bus last routed the picture to %s, and that source answers", route.address)
		if route.address == cec.InvalidPhysicalAddress {
			reason = "the adapter no longer claims the input"
		}
		fmt.Fprintf(n.log, "%s; the adapter on %s sent nothing, because %s\n", prefix, n.machine, reason)
		return
	}
	n.answer(prefix, own, room)
}

// answer broadcasts Active Source for the room's Display and logs the
// result after prefix.
func (n *cecNode) answer(prefix string, own cec.LogicalAddress, room *displaySource) {
	if failed, err := n.announceSource(own, room.physical); err != nil {
		if cec.IsGone(err) {
			n.fail(err)
			return
		}
		fmt.Fprintf(os.Stderr, "%s; the adapter on %s did not send %s: %v\n", prefix, n.machine, failed, err)
		return
	}
	fmt.Fprintf(n.log, "%s: the adapter on %s answered with Active Source for Display %s at %s\n", prefix, n.machine, room.display, room.physical)
}
