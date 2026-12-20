package main

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

// A receiver can still report standby after accepting power On. If the
// next request asks for standby, the old report must not suppress that
// second send. A pending target only affects a new, explicit request.
// No report or timeout triggers a retry.
type routeTarget struct {
	pending atomic.Pointer[string]
}

func (t *routeTarget) reversing(target string) bool {
	waiting := t.pending.Load()
	return waiting != nil && *waiting != target
}

// Arm before sending. A receiver can report the change before the
// driver's setter returns.
func (t *routeTarget) send(target string, send func() error) error {
	previous := t.pending.Swap(&target)
	err := send()
	// Canceling a request can lose the HTTP response after the amp
	// accepted the input. A reversal must still be sent in that case.
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.pending.CompareAndSwap(&target, previous)
	}
	return err
}

func (t *routeTarget) confirm(value string) {
	if waiting := t.pending.Load(); waiting != nil && *waiting == value {
		t.pending.CompareAndSwap(waiting, nil)
	}
}

func (u *receiverUnit) observeRoute(event equipment.Event) {
	if event.Field == equipment.EventReachable && event.State.Reachable != equipment.ConditionTrue {
		u.route.powerSent.pending.Store(nil)
		u.route.inputSent.pending.Store(nil)
		u.route.modeSent.pending.Store(nil)
	}
	if event.Zone == equipment.MainZone {
		main := mainZone(event.State)
		switch event.Field {
		case equipment.EventPower:
			u.route.powerSent.confirm(string(main.Power))
		case equipment.EventInput:
			u.route.inputSent.confirm(main.Input)
		case equipment.EventSoundMode:
			if waiting := u.route.modeSent.pending.Load(); waiting != nil && u.driver.SameSoundMode(*waiting, main.SoundMode) {
				u.route.modeSent.pending.CompareAndSwap(waiting, nil)
			}
		}
	}
	if q := u.route.active.Load(); q != nil {
		sendWake(q.reported)
	}
}

func (u *receiverUnit) sendMainPower(on bool) error {
	return u.route.powerSent.send(string(commandedPower(on)), func() error {
		return u.driver.SetPower(equipment.MainZone, on)
	})
}
