package main

// The node workload's record of the active source on its adapter's
// bus, and the claim of the input that a wake sends and then guards.
// CEC has no message that asks the TV for its current input, so the
// last Active Source on the bus is the only evidence of it. A TV can
// switch to its own apps, or to an input without CEC, without sending
// Active Source, so the recorded source can differ from what the TV
// shows.

import (
	"context"
	"fmt"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// noteSource records the physical address of an Active Source that the
// adapter received or sent, and moves the route to it. It marks the
// status entry for writing when the address changed, and signals
// n.sources so that a wake's guard checks the route.
//
// An Active Source for 0.0.0.0 comes only from the TV, when a person
// switches it to its own tuner or apps (HDMI-CEC 1.3a, CEC 13.2.2), so
// that route counts as a person's choice.
func (n *cecNode) noteSource(address cec.PhysicalAddress) {
	n.mutex.Lock()
	changed := n.source != address
	n.source = address
	n.route = routeState{address: address, known: true, chosen: address == 0, by: cec.OpActiveSource, words: "Active Source for " + address.String()}
	if address == 0 {
		n.choice++
		n.route.at = time.Now()
		n.lastChoice = n.route
	}
	n.mutex.Unlock()
	if changed {
		n.markDirty()
	}
	sendWake(n.sources)
}

// currentSource returns the address of the last Active Source that the
// adapter received or sent.
func (n *cecNode) currentSource() cec.PhysicalAddress {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	return n.source
}

// checkedClaim sends Image View On to the TV and then broadcasts Active
// Source for physical. HDMI-CEC 1.3a, CEC 13.1.2, says a source that
// needs the screen sends Image View On with each Active Source, because
// it cannot know whether the TV is in standby. A TV that shows its own
// apps switches input on that pair but not on Active Source alone. So a
// wake and a show command claim the input here, and a reply to another
// device's request calls announceSource. On a failure it returns the
// name of the message that failed, with the error.
func (n *cecNode) checkedClaim(own cec.LogicalAddress, physical cec.PhysicalAddress, current func() bool) (string, error) {
	if err := n.sendClaimFrame(cec.ImageViewOn(own, cec.AddressTV)); err != nil {
		return "Image View On", err
	}
	if !current() {
		return "Active Source", context.Canceled
	}
	return n.announceSource(own, physical)
}

// announceSource broadcasts Active Source for physical and records it
// with noteSource. The kernel does not deliver an adapter's own
// messages back to it, so without this record a wake's guard would not
// see its own claim. On a failure it returns the name of the message
// that failed, with the error.
func (n *cecNode) announceSource(own cec.LogicalAddress, physical cec.PhysicalAddress) (string, error) {
	if err := n.sendClaimFrame(cec.ActiveSource(own, physical)); err != nil {
		return "Active Source for " + physical.String(), err
	}
	n.noteSource(physical)
	return "", nil
}

// A successful ioctl can report a failed transmission. Acked means
// the kernel set TX_OK, which for a broadcast tells us the frame went
// out, not whether the TV switched inputs.
func (n *cecNode) sendClaimFrame(frame cec.Message) error {
	result, err := n.device.Transmit(frame, 0, 0)
	if err != nil {
		return err
	}
	if !result.Acked {
		if result.Status == "" {
			return fmt.Errorf("the kernel reported no CEC transmit status")
		}
		return fmt.Errorf("kernel TX status %s", result.Status)
	}
	return nil
}

// claimSource claims the input for the adapter's own physical address,
// then guards the claim for cecWakeGuard. When another source sends
// Active Source, the adapter waits cecWakeSettle and claims again, up
// to cecWakeReclaims more times.
//
// The guard takes the input back from a source that claims it without
// a person, such as a streaming player that wakes with the room. It
// never takes the input back from a person. A Set Stream Path from the
// TV's menu, a Routing Change from a switch's front panel (HDMI-CEC
// 1.3a, CEC 13.2.2), an Active Source for 0.0.0.0 from the TV's own
// tuner or apps, and a Standby each end the guard with reasonChosen.
// guardMove makes the exception for the TV's own Set Stream Path just
// after the first claim. An Active Source from another adapter on the
// bus means a later wake there, and ends the guard with
// reasonSuperseded.
//
// When the TV itself just selected the Display (consumeStreamPath), each claim
// is Active Source alone, because the TV is on and already shows that
// input.
func (n *cecNode) claimSource(ctx context.Context, job *wakeJob, own cec.LogicalAddress, physical cec.PhysicalAddress, display string, choice uint64) powerResult {
	drainWakes(n.sources)
	claim := claimWords{pair: !n.consumeStreamPath(physical)}
	sends := 0
	var began time.Time
	current := func() bool { return job.current(began) }
	send := func() *powerResult {
		if !current() {
			return &powerResult{stopped: true}
		}
		var failed string
		var err error
		if claim.pair {
			failed, err = n.checkedClaim(own, physical, current)
		} else {
			failed, err = n.announceSource(own, physical)
		}
		switch {
		case err == context.Canceled:
			return &powerResult{stopped: true}
		case err != nil && cec.IsGone(err):
			n.fail(err)
			return &powerResult{stopped: true, log: fmt.Sprintf("the adapter on %s was removed while it sent %s: %v", n.machine, failed, err)}
		case err != nil:
			message := fmt.Sprintf("the adapter on %s did not send %s: %v", n.machine, failed, err)
			return &powerResult{verdict: verdict{ConditionFalse, reasonRefused, message}, log: message}
		}
		sends++
		return nil
	}
	if ended := send(); ended != nil {
		return *ended
	}
	n.mutex.Lock()
	began = time.Now()
	n.firstClaim, n.guarded = began, physical
	n.mutex.Unlock()
	defer func() {
		n.mutex.Lock()
		n.firstClaim = time.Time{}
		n.mutex.Unlock()
	}()
	stopped := func() powerResult {
		return powerResult{stopped: true, log: fmt.Sprintf("the adapter on %s sent %s for %s %s, and the wake stopped after %s", n.machine, claim, physical, times(sends), elapsed(time.Since(began)))}
	}
	guard := time.NewTimer(cecWakeGuard)
	defer guard.Stop()
	taken, takenBy, takenAfter := 0, cec.InvalidPhysicalAddress, time.Duration(0)
	for guarding := true; guarding; {
		select {
		case <-ctx.Done():
			return stopped()
		case <-guard.C:
			guarding = false
			continue
		case <-n.sources:
		}
		route, holder := n.guardView(choice, physical)
		switch guardMove(route, holder, physical, began) {
		case moveNone:
			continue
		case moveChosen:
			return chosenVerdict(n.machine, claim, physical, display, sends, route, route.at.Sub(began))
		}
		if machine, other := job.others[holder]; other {
			message := fmt.Sprintf("the adapter on %s sent %s for %s, Display %s, %s, and the adapter on %s sent Active Source for %s after %s, so the guard ended",
				n.machine, claim, physical, display, times(sends), machine, holder, elapsed(time.Since(began)))
			return powerResult{verdict: verdict{ConditionFalse, reasonSuperseded, message}, log: message}
		}
		if taken == 0 {
			takenAfter = time.Since(began)
		}
		taken, takenBy = taken+1, holder
		if sends > cecWakeReclaims {
			continue
		}
		select {
		case <-ctx.Done():
			return stopped()
		case <-time.After(cecWakeSettle):
		}
		route, holder = n.guardView(choice, physical)
		switch guardMove(route, holder, physical, began) {
		case moveNone:
			continue
		case moveChosen:
			return chosenVerdict(n.machine, claim, physical, display, sends, route, route.at.Sub(began))
		}
		if ended := send(); ended != nil {
			return *ended
		}
	}
	return sourceVerdict(n.machine, claim, physical, display, n.currentSource(), sends, taken, takenBy, takenAfter)
}

// guardMovement classifies one change of the route for a wake's guard.
type guardMovement int

const (
	// moveNone needs no action: the route leads to the Display, or the
	// message that moved it is not a claim.
	moveNone guardMovement = iota
	// moveChosen is a person's choice of another source. It ends the
	// guard.
	moveChosen
	// moveClaimed is another source's Active Source. The guard takes
	// the input back.
	moveClaimed
)

// Judge a Set Stream Path by when the adapter heard it. A player can
// answer after the grace period, or the period can end while the guard
// waits to reclaim the input. Neither makes the TV's startup switch a
// person's choice.
func (route routeState) startupPath(firstClaim time.Time) bool {
	since := route.at.Sub(firstClaim)
	return route.chosen && route.by == cec.OpSetStreamPath && since >= 0 && since < cecBootGrace
}

func guardMove(route routeState, holder, physical cec.PhysicalAddress, firstClaim time.Time) guardMovement {
	if route.startupPath(firstClaim) {
		if holder == physical || holder == cec.InvalidPhysicalAddress {
			return moveNone
		}
		return moveClaimed
	}
	switch {
	case route.leadsTo(physical) || (!route.chosen && route.by != cec.OpActiveSource):
		return moveNone
	case route.chosen:
		return moveChosen
	}
	return moveClaimed
}

// claimWords is what each claim of one wake sends: Image View On and
// Active Source, or Active Source alone.
type claimWords struct {
	pair bool
}

func (c claimWords) String() string {
	if c.pair {
		return "Image View On and Active Source"
	}
	return "Active Source"
}

// A later selection of this display restores the guard. Ignore choices
// from before the wake, even on the same clock tick.
func (n *cecNode) guardView(choice uint64, physical cec.PhysicalAddress) (routeState, cec.PhysicalAddress) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	if n.choice != choice && !n.lastChoice.leadsTo(physical) {
		return n.lastChoice, n.source
	}
	return n.route, n.source
}

// A TV can send the same message on its own or in response to a
// remote. Report what the adapter heard and why the guard stopped.
func chosenVerdict(machine string, claim claimWords, physical cec.PhysicalAddress, display string, sends int, route routeState, after time.Duration) powerResult {
	message := fmt.Sprintf("the adapter on %s sent %s for %s, Display %s, %s, and heard %s after %s. The guard treated that message as a choice and stopped claiming the input",
		machine, claim, physical, display, times(sends), route.words, elapsed(after))
	return powerResult{verdict: verdict{ConditionFalse, reasonChosen, message}, log: message}
}

// sourceVerdict builds the result for a guard that ran for the whole
// cecWakeGuard: reasonConfirmed when the last Active Source on the bus
// is the adapter's own, and reasonTaken when it is another source's.
func sourceVerdict(machine string, claim claimWords, physical cec.PhysicalAddress, display string, holder cec.PhysicalAddress, sends, taken int, takenBy cec.PhysicalAddress, takenAfter time.Duration) powerResult {
	message := fmt.Sprintf("the adapter on %s sent %s for %s, Display %s, %s", machine, claim, physical, display, times(sends))
	if taken == 0 {
		message += fmt.Sprintf(", and no other source claimed the input in the %s after", elapsed(cecWakeGuard))
	} else {
		message += fmt.Sprintf(", because the source at %s claimed the input %s, first after %s", takenBy, times(taken), elapsed(takenAfter))
	}
	if holder == physical {
		message += fmt.Sprintf("; the last Active Source on the bus is %s", physical)
		return powerResult{verdict: verdict{ConditionTrue, reasonConfirmed, message}, log: message}
	}
	message += fmt.Sprintf("; the source at %s holds the input, and the adapter sends the pair at most %s for one wake", holder, times(cecWakeReclaims+1))
	return powerResult{verdict: verdict{ConditionFalse, reasonTaken, message}, log: message}
}
