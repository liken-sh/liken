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
	owner    powerOwner
	id       string
	show     string
	finished chan struct{}
	request  *Television
	stop     func()
}

type powerOwner struct {
	bus, television string
	commands        bool
	display         string
	physical        cec.PhysicalAddress
	mode            *sync.WaitGroup
	watch           uint64
}

func (d *directPowerState) reset() {
	if d.stop != nil {
		d.stop()
	}
	*d = directPowerState{}
}

// A replacement list can hide a change of owner. A watch that resumes
// from its last version still delivers every change, so the adapter
// can finish a wake already in progress.
func (n *cecNode) powerWatchRelisting() {
	n.powerWatch.Add(1)
	sendWake(n.wake)
}

func (n *cecNode) prepareDirectPower(bus *CECBus, tv *Television, commands bool) bool {
	d := &n.direct
	adapter, _ := bus.Spec.names(n.machine)
	_, physical, speaks := n.speaksFor(bus, adapter.Display)
	if (!commands && !speaks) || tv == nil {
		d.reset()
		return false
	}
	owner := powerOwner{bus: bus.Metadata.UID, television: tv.Metadata.UID, mode: n.modeWork, watch: n.powerWatch.Load(), commands: commands}
	if speaks {
		owner.display, owner.physical = adapter.Display, physical
	}
	if owner != d.owner {
		if owner.watch != d.owner.watch && d.waking() {
			fmt.Fprintf(n.log, "Television %s: stopping wake %q because the CECBus or Television watch needed a new list and may have missed a change of owner\n", d.request.Metadata.Name, d.id)
		}
		d.reset()
		// The informer can still show the previous writer's copy when
		// the adapter takes over or a watch needs a new list. Record
		// the live list in the memo so the next pass cannot go back
		// to that copy.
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
		d.show = current.commandID("show")
		if command := current.powerCommand(); command != nil {
			d.id = command.ID
		}
		return false
	}
	if d.request != nil && !d.request.matchesRequest(tv, "power") {
		d.stop()
		d.stop, d.request = nil, nil
	}
	command := tv.powerCommand()
	if command == nil || command.ID == "" || command.ID == d.id {
		return false
	}
	d.id = command.ID
	if command.Display == nil {
		if !commands {
			return false
		}
	} else if !owner.handles(bus, *command.Display) {
		return false
	}
	result := tv.powerResult()
	return result == nil || result.ID != command.ID
}

func (n *cecNode) startDirectPower(bus *CECBus, tv *Television, own cec.LogicalAddress) {
	ctx, cancel := context.WithCancel(n.modeContext)
	done := make(chan struct{})
	owner := n.direct.owner
	n.direct.request = tv
	n.direct.finished = done
	var others map[cec.PhysicalAddress]string
	if cmd := tv.powerCommand(); cmd.Display != nil {
		others = othersOf(bus, n.machine, n.liveness())
	}
	n.mutex.Lock()
	choice := n.choice
	// A Set Stream Path wakes the screen through a separate operator.
	// A second choice can reach the adapter before the wake returns.
	if cmd, path := tv.powerCommand(), n.streamPath; cmd.Display != nil && path != nil && path.display == *cmd.Display && n.now().Sub(path.at) < tvCommandLifetime {
		choice = path.choice
	}
	n.mutex.Unlock()
	n.direct.stop = func() {
		cancel()
		<-done
	}
	n.modeWork.Go(func() {
		defer close(done)
		defer cancel()
		n.applyDirectPower(ctx, tv, own, owner, choice, others)
	})
}

// The watch can lag behind a change to Listen or the arrival of a
// higher priority adapter. Recheck the bus before each direct frame.
// Only a machine behind another adapter needs to list the pods.
func (n *cecNode) currentSender(ctx context.Context, name, uid string, own cec.LogicalAddress, display string) bool {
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
	if display != "" {
		address, _, speaks := n.speaksWithPods(bus, display, pods)
		return speaks && address == own
	}
	address, commands := n.commandsWithPods(bus, pods)
	return commands && address == own
}

func rejectPowerCommand(tv *Television, now time.Time) string {
	cmd := tv.powerCommand()
	if cmd.Display != nil && (cmd.Power != "On" || *cmd.Display == "") {
		return "InvalidCommand"
	}
	return rejectTVCommand(tv, cmd.At, cmd.Power, now)
}

const tvCommandLifetime = 5 * time.Second

func rejectTVCommand(tv *Television, atTime, power string, now time.Time) string {
	at, err := time.Parse(time.RFC3339Nano, atTime)
	switch {
	case err != nil, power != "Read" && power != "On" && power != "Standby":
		return "InvalidCommand"
	case now.Before(at), now.Sub(at) >= tvCommandLifetime:
		return "Expired"
	case tv.powerPending():
		return "PowerPending"
	}
	return ""
}

func (n *cecNode) applyDirectPower(ctx context.Context, tv *Television, own cec.LogicalAddress, owner powerOwner, choice uint64, others map[cec.PhysicalAddress]string) {
	cmd := tv.powerCommand()
	result := TelevisionPowerResult{ID: cmd.ID, Result: "Started"}
	reason := rejectPowerCommand(tv, n.now())
	if n.powerWatch.Load() != owner.watch || !n.recordTVResult(ctx, tv, "power", result) {
		return
	}
	if cmd.Display != nil && (*cmd.Display != owner.display || !tv.wired(*cmd.Display, owner.physical)) {
		reason = "UnknownDisplay"
	}
	current := func() bool {
		if cmd.Display != nil {
			return n.currentDisplay(ctx, tv, "power", owner, own, false) && !n.choseAnother(choice, owner.physical)
		}
		check, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return n.currentSender(check, tv.bus(), owner.bus, own, "") &&
			n.currentCommand(check, tv, "power") != nil && n.powerWatch.Load() == owner.watch
	}
	if reason == "" {
		if !current() {
			if cmd.Display != nil && n.choseAnother(choice, owner.physical) {
				result.Result, result.Reason = "Failed", reasonChosen
				n.recordTVResult(ctx, tv, "power", result)
			}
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
		if cmd.Display != nil {
			n.allowWakeReply(ctx, owner, choice)
		}
		budget := &commandBudget{current: current}
		key := commandKey{tv.Metadata.UID, cmd.ID}
		applied := n.confirmPower(ctx, budget, key, own, target)
		if applied.stopped || applied.verdict.status != ConditionTrue {
			n.endWakeReply()
		}
		if applied.stopped {
			if cmd.Display != nil && n.choseAnother(choice, owner.physical) {
				result.Result, result.Reason = "Failed", reasonChosen
				n.recordTVResult(ctx, tv, "power", result)
			}
			return
		}
		result.Power, result.Reason = applied.reading, applied.verdict.reason
		switch {
		case applied.verdict.status != ConditionTrue:
			result.Result = "Failed"
		case cmd.Display != nil:
			result.Result, result.Reason = n.selectDisplay(ctx, tv, owner, own, choice, others, &result)
			n.endWakeReply()
		case budget.sends == 0:
			result.Result = "Unchanged"
		default:
			result.Result = "Sent"
		}
	}
	fmt.Fprintf(n.log, "Television %s: power command %q (%s): %s (%s)\n", tv.Metadata.Name, cmd.ID, cmd.Power, result.Result, result.Reason)
	n.recordTVResult(ctx, tv, "power", result)
}
