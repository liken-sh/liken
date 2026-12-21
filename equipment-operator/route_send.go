package main

import (
	"context"
	"time"

	"github.com/liken-sh/liken/equipment-operator/denon"
	"github.com/liken-sh/liken/equipment-operator/equipment"
)

// Each step checks the live request. A new owner can have written the
// Receiver while its watch event still waits behind the power report.
func (u *receiverUnit) sendRoute(ctx context.Context, q *routeRequest, current func(*Receiver) bool) (string, string) {
	sent := false
	for _, step := range []string{"power", "input", "soundMode"} {
		if step == "power" && q.Power == "" || step == "input" && q.Input == "" || step == "soundMode" && q.SoundMode == "" {
			continue
		}
		if !u.routeStillCurrent(ctx, q, current) {
			return "Failed", "Interrupted"
		}
		changed, reason := u.sendRouteStep(ctx, q, step, sent)
		switch reason {
		case "Expired":
			return "Rejected", reason
		case "AlreadySet", "ReceiverOff":
			return "Unchanged", reason
		case "":
		default:
			return "Failed", reason
		}
		sent = sent || changed
		if changed && step == "power" && (q.Input != "" || q.SoundMode != "") {
			u.awaitRoutePower(ctx, q)
		}
	}
	if sent {
		return "Sent", "CommandSent"
	}
	return "Unchanged", "AlreadySet"
}

func (u *receiverUnit) routeStillCurrent(ctx context.Context, q *routeRequest, current func(*Receiver) bool) bool {
	read, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	r, err := GetReceiver(u.client.withContext(read), u.name)
	if err != nil || read.Err() != nil || !current(r) {
		return false
	}
	result := r.Status.Results.entry("route")
	return result != nil && result.ID == q.ID && result.Result == "Started"
}

func (u *receiverUnit) sendRouteStep(ctx context.Context, q *routeRequest, step string, sent bool) (bool, string) {
	u.route.sending.Lock()
	defer u.route.sending.Unlock()
	if ctx.Err() != nil || q.disconnects != u.disconnects.Load() || !u.driver.MainRouteRead(true, false, false) {
		return false, "Interrupted"
	}
	if !sent && !time.Now().Before(q.expires) {
		return false, "Expired"
	}
	readInput := step == "input" && u.driver.MainRouteRead(false, true, false)
	readMode := step == "soundMode" && u.driver.MainRouteRead(false, false, true)
	reversePower := u.route.powerSent.reversing(q.Power)
	reverseInput := u.route.inputSent.reversing(q.Input)
	reverseMode := u.route.modeSent.reversing(q.SoundMode)
	state := u.driver.State()
	if state.Reachable != equipment.ConditionTrue || q.disconnects != u.disconnects.Load() {
		return false, "Interrupted"
	}
	zone := mainZone(state)
	on := zone.Power == equipment.PowerOn
	if q.Power == "" && !on {
		if sent {
			return false, "Interrupted"
		}
		return false, "ReceiverOff"
	}
	var err error
	switch step {
	case "power":
		if !reversePower && (q.Power == "On") == on {
			return false, ""
		}
		err = u.sendMainPower(q.Power == "On")
	case "input":
		if q.Power == "" && !readInput {
			return false, "Interrupted"
		}
		if !reverseInput && readInput && zone.Input == q.Input {
			if q.Power == "" {
				return false, "AlreadySet"
			}
			return false, ""
		}
		err = u.route.inputSent.send(q.Input, func() error { return u.driver.SetInputContext(ctx, equipment.MainZone, q.Input) })
	case "soundMode":
		if !reverseMode && readMode && u.driver.SameSoundMode(q.SoundMode, zone.SoundMode) {
			return false, ""
		}
		err = u.route.modeSent.send(q.SoundMode, func() error { return u.driver.SetSoundMode(equipment.MainZone, q.SoundMode) })
	}
	if err != nil {
		u.log.printf("route %q: setting %s: %v", q.ID, step, err)
		return false, "DeviceRefused"
	}
	return true, ""
}

// Some receivers accept the input even when the power reply never
// arrives. Bound the wait before trying the input.
const routePowerWait = 10 * time.Second

func (u *receiverUnit) awaitRoutePower(ctx context.Context, q *routeRequest) {
	deadline := time.After(routePowerWait)
	for q.disconnects == u.disconnects.Load() && u.route.powerSent.pending.Load() != nil {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			u.readings.reportCommand(denon.CommandTimeout)
			return
		case <-q.reported:
		}
	}
}
