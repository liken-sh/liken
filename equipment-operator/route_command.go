package main

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

type ReceiverRouteCommand struct {
	ID        string `json:"id"`
	At        string `json:"at"`
	Power     string `json:"power,omitempty"`
	Input     string `json:"input,omitempty"`
	SoundMode string `json:"soundMode,omitempty"`
}

type routeControl struct {
	// Only the pass updates the cursor and the last declaration.
	id        string
	power     equipment.Power
	sending   sync.Mutex
	active    atomic.Pointer[routeRequest]
	powerSent routeTarget
	inputSent routeTarget
	modeSent  routeTarget
}

type routeRequest struct {
	ReceiverRouteCommand
	generation  int64
	expires     time.Time
	rejection   string
	disconnects uint64
	cancel      context.CancelFunc
	reported    chan struct{}
}

func routeCommand(r *Receiver) *ReceiverRouteCommand {
	if r.Status.Commands == nil {
		return nil
	}
	return r.Status.Commands.Route
}

// Before a session or a power edit can take over, cancel a pending
// wake and let any driver call already in progress finish. Waiting for
// a power report or the API server here would block every other receiver.
func (u *receiverUnit) prepareRoute(r *Receiver) bool {
	power := r.Spec.Power
	pending := power != u.route.power || power != "" && power != u.powerApplied()
	u.route.power = power
	q := u.route.active.Load()
	if q == nil {
		return pending
	}
	cmd := routeCommand(r)
	// A route rejected on arrival will send nothing. Let its result
	// reach the client even if another pass sees the same session.
	takeover := q.rejection == "" && (pending || r.session() != nil)
	if takeover || cmd == nil || *cmd != q.ReceiverRouteCommand || q.generation != r.Metadata.Generation {
		q.cancel()
		u.route.sending.Lock()
		u.route.sending.Unlock()
	}
	return pending
}

func (u *receiverUnit) takeRouteCommand(r *Receiver, baseline, powerPending bool) {
	cmd := routeCommand(r)
	if cmd == nil || cmd.ID == "" || cmd.ID == u.route.id {
		return
	}
	u.route.id = cmd.ID
	if baseline {
		return
	}
	ctx, cancel := context.WithCancel(u.ctx)
	q := &routeRequest{
		ReceiverRouteCommand: *cmd,
		generation:           r.Metadata.Generation,
		disconnects:          u.disconnects.Load(),
		cancel:               cancel,
		reported:             make(chan struct{}, 1),
	}
	q.rejection = u.rejectRoute(q, r.session() != nil, powerPending)
	u.route.active.Store(q)
	goWork(ctx, func() {
		defer cancel()
		defer u.route.active.CompareAndSwap(q, nil)
		u.applyRoute(ctx, q)
	})
}

func (u *receiverUnit) rejectRoute(q *routeRequest, session, powerPending bool) string {
	at, err := time.Parse(time.RFC3339Nano, q.At)
	if err != nil {
		return "InvalidCommand"
	}
	q.expires = at.Add(5 * time.Second)
	if now := time.Now(); now.Before(at) || !now.Before(q.expires) {
		return "Expired"
	}
	selecting := q.Input != "" || q.SoundMode != ""
	switch {
	case session:
		return "SessionPresent"
	case powerPending:
		return "PowerPending"
	case q.Power == "" && !selecting, q.Power == "Standby" && selecting:
		return "InvalidCommand"
	case q.Power != "" && q.Power != "On" && q.Power != "Standby":
		return "InvalidCommand"
	case q.Power == "Standby" && !u.driver.HasStandby():
		return "UnsupportedStandby"
	case u.driver.State().Reachable == equipment.ConditionFalse:
		return "Unreachable"
	}
	return u.driver.ValidateRoute(q.Input, q.SoundMode)
}

func (u *receiverUnit) applyRoute(ctx context.Context, q *routeRequest) {
	current := func(r *Receiver) bool {
		cmd := routeCommand(r)
		return cmd != nil && *cmd == q.ReceiverRouteCommand && r.Metadata.UID != "" && r.Metadata.UID == u.reference.UID &&
			r.Metadata.Generation == q.generation && u.generation.Load() == q.generation && u.address == u.resolveAddress(&r.Spec)
	}
	if !u.recordCommandResult(ctx, "route", ReceiverCommandResult{ID: q.ID, Result: "Started"}, current) {
		return
	}
	result, reason := "Rejected", q.rejection
	if reason == "" {
		reason = u.awaitRouteRead(ctx, q)
	}
	if reason == "" {
		result, reason = u.sendRoute(ctx, q, current)
	}
	u.log.printf("route %q: %s (%s)", q.ID, result, reason)
	u.recordCommandResult(ctx, "route", ReceiverCommandResult{ID: q.ID, Result: result, Reason: reason}, current)
}

func (u *receiverUnit) awaitRouteRead(ctx context.Context, q *routeRequest) string {
	if !time.Now().Before(q.expires) {
		return "Expired"
	}
	expired := time.After(time.Until(q.expires))
	for {
		if q.disconnects != u.disconnects.Load() {
			return "Unreachable"
		}
		if u.driver.FirstReadDone() && u.driver.MainRouteRead(true, false, false) {
			// Selecting an input without power is conditional on it being
			// different. Only compare a report from this connection.
			checkInput := q.Power == "" && q.Input != "" && mainZone(u.driver.State()).Power == equipment.PowerOn
			if !checkInput || u.driver.MainRouteRead(false, true, false) {
				return ""
			}
		}
		select {
		case <-ctx.Done():
			return "Interrupted"
		case <-expired:
			return "Unreachable"
		case <-q.reported:
		}
	}
}
