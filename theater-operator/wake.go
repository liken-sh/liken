package main

import (
	"log/slog"
	"time"
)

// Keep the commands we saw at the start. A later command takes
// precedence even if the TV write is already waiting for a retry.
type tvWake struct {
	route, power, show string
	confirmed          bool
	limit              time.Time
}

func (r room) routed() bool {
	z := r.receiver.Status.Zones.Main
	return r.receiver.Status.reachable() && z.Power == "On" && z.Input == r.input.Name
}

func (r room) movedAway() bool {
	z := r.receiver.Status.Zones.Main
	return r.receiver.Status.reachable() && (z.Power == "Standby" || z.Power == "Off" || z.Input != "" && z.Input != r.input.Name)
}

func (h *history) startWake(r room) {
	clearPower(h)
	h.queue(r, "route", receipt{Power: "On", Input: r.input.Name, SoundMode: r.input.SoundMode}, ask{})
	if r.tv.Name == "" {
		return
	}
	if r.Spec.Wake.Strategy != "ReceiverFirst" {
		h.queue(r, "power", receipt{Power: "On", Display: r.display.Name}, ask{})
		return
	}
	now := time.Now()
	h.wake = &tvWake{
		route:     h.pending["route"].ID,
		power:     r.tv.Status.Commands["power"].ID,
		show:      r.tv.Status.Commands["show"].ID,
		confirmed: r.routed(),
		limit:     now.Add(8 * time.Second),
	}
	h.until = now
	if !h.wake.confirmed {
		h.until = h.wake.limit
	}
}

func (h *history) advanceWake(r room) {
	w := h.wake
	tv := r.tv.Status.Commands
	if c, ok := h.pending["power"]; ok && tv["power"].ID == c.ID {
		// The API server applied the patch but we lost the response.
		return
	}
	route := r.receiver.Status.Commands["route"].ID
	pending, retry := h.pending["route"]
	if route != w.route && (!retry || route != pending.replaces || !fresh(pending.At)) ||
		tv["power"].ID != w.power || tv["show"].ID != w.show ||
		w.confirmed && r.movedAway() {
		clearPower(h)
		return
	}
	if h.until.IsZero() {
		// Even after a timeout a late confirmation can be followed by
		// a manual change before a failed TV patch succeeds.
		w.confirmed = w.confirmed || r.routed()
		return
	}

	// An incomplete report breaks the settling interval. Remember
	// a previous match in case the next report shows a manual change.
	if !r.routed() {
		h.until = w.limit
	} else if h.until.Equal(w.limit) {
		w.confirmed = true
		seconds := 3
		if n := r.Spec.Wake.SettleSeconds; n != nil {
			seconds = *n
		}
		h.until = earlier(w.limit, time.Now().Add(time.Duration(seconds)*time.Second))
	}
	if !time.Now().Before(h.until) {
		// Use the scheduled time. A stall in another room must not
		// give an overdue command another five seconds to act.
		request := ask{At: h.until.UTC().Format(time.RFC3339Nano)}
		h.queue(r, "power", receipt{Power: "On", Display: r.display.Name}, request)
		slog.Info("Queued TV wake", "theater", r.key(), "id", h.pending["power"].ID, "at", request.At, "deadlineReached", h.until.Equal(w.limit))
		h.until = time.Time{}
	}
}
