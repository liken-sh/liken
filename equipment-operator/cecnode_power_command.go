package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// Only the pass changes the owner and the last ID it saw. Keep the ID
// even if the final status write fails. A later pass must never repeat
// a command that might have reached the TV.
type directPowerState struct {
	owner   powerOwner
	id      string
	request *Television
	stop    func()
}

type powerOwner struct {
	bus, television string
	mode            *sync.WaitGroup
	watch           uint64
}

func (d *directPowerState) reset() {
	if d.stop != nil {
		d.stop()
	}
	*d = directPowerState{}
}

// The CECBus and Television watches can miss a change of owner. The
// pass needs a new baseline even when no object changed.
func (n *cecNode) powerWatchReopened() {
	n.powerWatch.Add(1)
	sendWake(n.wake)
}

func (n *cecNode) prepareDirectPower(bus *CECBus, tv *Television, commands bool) bool {
	d := &n.direct
	if !commands || tv == nil {
		d.reset()
		return false
	}
	owner := powerOwner{bus.Metadata.UID, tv.Metadata.UID, n.modeWork, n.powerWatch.Load()}
	if owner != d.owner {
		d.reset()
		// The informer can still show the previous writer's copy when
		// the adapter takes over or a watch reopens. Record the live
		// list in the memo so the next pass cannot go back to that copy.
		list, err := readTelevisions(n.client, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "listing Televisions before accepting power commands on CECBus %s: %v\n", bus.Metadata.Name, err)
			n.retryLater()
			return false
		}
		current := televisionFor(list.Items, bus.Metadata.Name)
		if current == nil || current.Metadata.UID != tv.Metadata.UID {
			n.retryLater()
			return false
		}
		d.owner = owner
		if command := current.powerCommand(); command != nil {
			d.id = command.ID
		}
		return false
	}
	if d.request != nil && !d.request.matchesPowerRequest(tv) {
		d.stop()
		d.stop, d.request = nil, nil
	}
	command := tv.powerCommand()
	if command == nil || command.ID == "" || command.ID == d.id {
		return false
	}
	d.id = command.ID
	result := tv.powerResult()
	return result == nil || result.ID != command.ID
}

func (n *cecNode) startDirectPower(tv *Television, own cec.LogicalAddress) {
	ctx, cancel := context.WithCancel(n.modeContext)
	done := make(chan struct{})
	owner := n.direct.owner
	n.direct.request = tv
	n.direct.stop = func() {
		cancel()
		<-done
	}
	n.modeWork.Go(func() {
		defer close(done)
		defer cancel()
		n.applyDirectPower(ctx, tv, own, owner)
	})
}

// The watch can lag behind a change to Listen or the arrival of a
// higher priority adapter. Recheck the bus before each direct frame.
// Only a machine behind another adapter needs to list the pods.
func (n *cecNode) currentSender(ctx context.Context, name, uid string, own cec.LogicalAddress) bool {
	client := n.client.withContext(ctx)
	list, err := readCECBuses(client, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "checking the adapter for CECBus %s: %v\n", name, err)
		return false
	}
	declared, discovered, _ := n.busesForMachine(list)
	buses := append(declared, discovered...)
	if len(buses) == 0 {
		return false
	}
	bus := buses[0]
	if bus.Metadata.Name != name || bus.Metadata.UID != uid || bus.Spec.Mode != CECControl {
		return false
	}
	var pods podLiveness
	if bus.Spec.Adapters[0].Machine != n.machine {
		pods, err = readCECPods(client, nil, n.namespace, n.now())
		if err != nil {
			fmt.Fprintf(os.Stderr, "checking the adapters' pods for CECBus %s: %v\n", name, err)
			return false
		}
	}
	address, commands := n.commandsWithPods(bus, pods)
	return commands && address == own
}

func rejectPowerCommand(tv *Television, now time.Time) string {
	cmd := tv.powerCommand()
	at, err := time.Parse(time.RFC3339Nano, cmd.At)
	switch {
	case err != nil, cmd.Power != "Read" && cmd.Power != "On" && cmd.Power != "Standby":
		return "InvalidCommand"
	case now.Before(at), now.Sub(at) >= 5*time.Second:
		return "Expired"
	case tv.Status.Session != nil:
		return "SessionPresent"
	case tv.powerPending():
		return "PowerPending"
	}
	return ""
}

func (n *cecNode) applyDirectPower(ctx context.Context, tv *Television, own cec.LogicalAddress, owner powerOwner) {
	cmd := tv.powerCommand()
	result := TelevisionPowerResult{ID: cmd.ID, Result: "Started"}
	reason := rejectPowerCommand(tv, n.now())
	if n.powerWatch.Load() != owner.watch || !n.recordPowerResult(ctx, tv, result) {
		return
	}
	current := func() bool {
		check, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return n.currentSender(check, tv.bus(), owner.bus, own) &&
			n.currentPowerCommand(check, tv) && n.powerWatch.Load() == owner.watch
	}
	if reason == "" {
		if !current() {
			return
		}
		// The claim can wait out an API retry. Once the sequence
		// starts, the TV gets the full time to answer.
		reason = rejectPowerCommand(tv, n.now())
	}
	switch {
	case reason != "":
		result.Result, result.Reason = "Rejected", reason
	case cmd.Power == "Read":
		power, err := n.readTVPower(own)
		if err != nil {
			return
		}
		result.Power = power.String()
		result.Result, result.Reason = "Sent", reasonConfirmed
		if result.Power == "" {
			result.Result, result.Reason = "Failed", "NoReply"
		}
	default:
		target := cec.PowerOn
		if cmd.Power == "Standby" {
			target = cec.PowerStandby
		}
		budget := &commandBudget{current: current}
		key := commandKey{tv.Metadata.UID, cmd.ID}
		applied := n.confirmPower(ctx, budget, key, own, target)
		if applied.stopped {
			return
		}
		result.Power, result.Reason = applied.reading, applied.verdict.reason
		switch {
		case applied.verdict.status != ConditionTrue:
			result.Result = "Failed"
		case budget.sends == 0:
			result.Result = "Unchanged"
		default:
			result.Result = "Sent"
		}
	}
	fmt.Fprintf(n.log, "Television %s: power command %q (%s): %s (%s)\n", tv.Metadata.Name, cmd.ID, cmd.Power, result.Result, result.Reason)
	n.recordPowerResult(ctx, tv, result)
}
