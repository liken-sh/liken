package main

import (
	"context"
	"fmt"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// Only the adapter that announces the requested address can select it.
// Let the command adapter reject a display that isn't on this bus.
func (owner powerOwner) handles(bus *CECBus, display string) bool {
	for _, adapter := range bus.Spec.Adapters {
		if adapter.Display == display {
			return owner.display == display
		}
	}
	return owner.commands
}

func (n *cecNode) currentDisplay(ctx context.Context, tv *Television, entry string, owner powerOwner, own cec.LogicalAddress, ready bool) bool {
	check, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if !n.currentSender(check, tv.bus(), owner.bus, own, owner.display) {
		return false
	}
	live := n.currentCommand(check, tv, entry)
	if live == nil || !live.wired(owner.display, owner.physical) || n.powerWatch.Load() != owner.watch {
		return false
	}
	display, err := GetDisplay(n.client.withContext(check), owner.display)
	if err != nil || display.Status.Node != n.machine || display.Status.PhysicalAddress != owner.physical.String() {
		return false
	}
	return check.Err() == nil && (!ready || live.ready(display, owner.physical))
}

func (n *cecNode) choseAnother(choice uint64, physical cec.PhysicalAddress) bool {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	return n.choice != choice && !n.route.leadsTo(physical)
}

// A wake starts while a screen pod is still starting. Wait for its
// picture without sending Active Source for a blank input. The TV can
// choose another route during the wait, before the usual guard starts.
func (n *cecNode) selectDisplay(ctx context.Context, tv *Television, owner powerOwner, own cec.LogicalAddress, choice uint64, others map[cec.PhysicalAddress]string, result *TelevisionPowerResult) (string, string) {
	current := func() bool { return n.currentDisplay(ctx, tv, "power", owner, own, true) }
	at, _ := time.Parse(time.RFC3339Nano, tv.powerCommand().At)
	expired := time.NewTimer(cecWakeFresh - n.now().Sub(at))
	defer expired.Stop()
	for {
		n.mutex.Lock()
		changed := n.choice != choice && !n.route.leadsTo(owner.physical)
		ready := n.awake != nil && n.awake.uid == tv.Metadata.UID && n.awake.display == owner.display
		n.mutex.Unlock()
		if changed {
			return "Failed", reasonChosen
		}
		if ready {
			break
		}
		select {
		case <-ctx.Done():
			return "Failed", reasonSuperseded
		case <-expired.C:
			return "Failed", reasonTooLate
		case <-n.sourceReady:
		case <-n.sources:
		}
	}
	job := &wakeJob{others: others}
	// A TV can choose a different input during the API reads, even
	// between Image View On and Active Source. Only a completed claim
	// starts the grace period for a TV that is still booting.
	job.current = func(firstClaim time.Time) bool {
		if !current() {
			return false
		}
		if firstClaim.IsZero() {
			return !n.choseAnother(choice, owner.physical)
		}
		route, holder := n.guardView(choice, owner.physical)
		return guardMove(route, holder, owner.physical, firstClaim) != moveChosen
	}
	claim := n.claimSource(ctx, job, own, owner.physical, owner.display, choice)
	if claim.log != "" {
		fmt.Fprintf(n.log, "Television %s: %s\n", tv.Metadata.Name, claim.log)
	}
	if claim.stopped {
		if n.choseAnother(choice, owner.physical) {
			return "Failed", reasonChosen
		}
		return "Failed", reasonSuperseded
	}
	if claim.verdict.status != ConditionTrue {
		return "Failed", claim.verdict.reason
	}
	// A TV can enter standby without sending a message. Requesting
	// system audio then could turn a sleeping receiver back on.
	if !current() {
		return "Failed", reasonSuperseded
	}
	power, err := n.readTVPower(own)
	result.Power = power.String()
	if err != nil || power != cec.PowerOn {
		return "Failed", reasonUnconfirmed
	}
	if via := viaOf(tv, owner.display); via != nil && current() && !n.choseAnother(choice, owner.physical) {
		audio := n.requestSystemAudio(ctx, own, owner.physical, owner.display, via)
		fmt.Fprintf(n.log, "Television %s: %s\n", tv.Metadata.Name, audio)
	}
	return "Sent", reasonConfirmed
}

func (d *directPowerState) waking() bool {
	if d.request == nil || d.request.powerCommand().Power != "On" {
		return false
	}
	select {
	case <-d.finished:
		return false
	default:
		return true
	}
}

func (n *cecNode) passDirectShow(bus *CECBus, tv *Television) {
	show := tv.showCommand()
	d := &n.direct
	owner := d.owner
	if show == nil || show.ID == "" || show.ID == d.show || owner.mode == nil {
		return
	}
	d.show = show.ID
	if !owner.handles(bus, show.Display) {
		return
	}
	result := TelevisionPowerResult{ID: show.ID, Result: "Started"}
	n.mutex.Lock()
	choice := n.choice
	n.mutex.Unlock()
	ctx := n.modeContext
	if !n.recordTVResult(ctx, tv, "show", result) {
		return
	}
	own, physical, speaks := n.speaksFor(bus, show.Display)
	current := func() bool {
		return n.currentDisplay(ctx, tv, "show", owner, own, true) && !n.choseAnother(choice, physical)
	}
	switch reason := rejectTVCommand(tv, show.At, "On", n.now()); {
	case reason != "":
		result.Result, result.Reason = "Rejected", reason
	case !speaks || !tv.wired(show.Display, physical):
		result.Result, result.Reason = "Rejected", "UnknownDisplay"
	case d.waking():
		result.Result, result.Reason = "Unchanged", "Waking"
	case !current():
		result.Result, result.Reason = "Rejected", "SourceNotReady"
	case rejectTVCommand(tv, show.At, "On", n.now()) != "":
		result.Result, result.Reason = "Rejected", "Expired"
	default:
		result.Result, result.Reason = "Sent", reasonConfirmed
		if failed, err := n.checkedClaim(own, physical, current); err == context.Canceled {
			result.Result, result.Reason = "Failed", reasonSuperseded
		} else if err != nil {
			fmt.Fprintf(n.log, "Television %s: the adapter on %s did not send %s: %v\n", tv.Metadata.Name, n.machine, failed, err)
			result.Result, result.Reason = "Failed", reasonRefused
			if cec.IsGone(err) {
				n.fail(err)
			}
		}
	}
	n.recordTVResult(ctx, tv, "show", result)
}
