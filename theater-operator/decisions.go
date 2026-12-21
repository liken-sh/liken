package main

import (
	"crypto/rand"
	"time"
)

type history struct {
	binding    binding
	generation int64
	previous   Activity
	proposal   comparison
	remote     string
	screenAsk  *ask
	pending    map[string]command
	sent       map[string]receipt
	wake       *tvWake
	reading    string
	until      time.Time
	off        bool
}

func (h *history) deadline() time.Time { return h.until }

type command struct {
	receipt
	replaces string
	level    float64
	mute     bool
}

func (r room) device(kind string) Device {
	if kind == "route" || kind == "volume" {
		return r.receiver.Status.Device
	}
	return r.tv.Status.Device
}

func (h *history) queue(r room, kind string, target receipt, request ask) {
	target.ID = r.UID + "/" + rand.Text()
	// Equipment checks freshness again before touching the device. A
	// delayed watch or power read must not give a press another five seconds.
	target.At = request.At
	if target.At == "" {
		target.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	h.pending[kind] = command{target, r.device(kind).Commands[kind].ID, request.Level, request.Mute}
}

func fresh(at string) bool {
	t, err := time.Parse(time.RFC3339Nano, at)
	age := time.Since(t)
	return err == nil && age >= 0 && age < 5*time.Second
}

func rises(a, b Activity) bool { return a.Active && !b.Active || a.Awake && !b.Awake }

func next(a, b ask) bool { return a.ID > b.ID && fresh(a.At) }

// A player can withdraw a request before the next press. Keep the
// highest IDs for the session so an old request cannot look new again.
func (h *history) remember(a Activity) {
	before := h.previous
	h.previous = a
	h.previous.InputAsk.ID = max(before.InputAsk.ID, a.InputAsk.ID)
	h.previous.PowerAsk.ID = max(before.PowerAsk.ID, a.PowerAsk.ID)
	h.previous.VolumeAsk.ID = max(before.VolumeAsk.ID, a.VolumeAsk.ID)
}

func (o *operator) decide(r room, h *history) {
	a := r.control.Status.Player.Activity
	off := r.control.Status.Player.Power == "Off"
	before := h.previous
	remote := r.tv.Status.Requests[r.display.Name]
	if h.binding != r.binding() || h.generation != r.Generation {
		*h = history{binding: r.binding(), generation: r.Generation, previous: a, off: off, remote: remote.ID, pending: map[string]command{}, sent: map[string]receipt{}}
		if p := r.control.Status.Provider; p != nil && p.Session == h.binding.Session {
			h.screenAsk = p.ScreenAsk
			if p.ScreenAsk != nil {
				o.screenSequence = max(o.screenSequence, p.ScreenAsk.ID)
			}
		}
		return
	}
	h.remember(a)
	if remote.ID != h.remote {
		h.remote = remote.ID
		if fresh(remote.At) && (remote.Action == "Wake" || remote.Action == "Sleep") {
			o.screenSequence++
			h.screenAsk = &ask{ID: o.screenSequence, At: remote.At, Action: remote.Action, Cause: remote.Cause}
		}
	}
	// A failed write can still be queued when media withdraws a press.
	// Dropping an input request must leave a wake or standby intact.
	if a.InputAsk != before.InputAsk {
		delete(h.pending, "show")
		if h.pending["route"].Power == "" {
			delete(h.pending, "route")
		}
	}
	if a.VolumeAsk != before.VolumeAsk {
		delete(h.pending, "volume")
	}
	if next(a.VolumeAsk, before.VolumeAsk) && r.acceptsLevel(a.VolumeAsk.Level) {
		h.queue(r, "volume", receipt{}, a.VolumeAsk)
	}
	// The power edit can arrive before the screen wakes or playback
	// stops. Retire the previous decision even if neither flag changed.
	if off != h.off || off && a.PowerAsk != before.PowerAsk {
		clearPower(h)
		h.off = off
	}
	switch {
	case off && next(a.PowerAsk, before.PowerAsk) && a.PowerAsk.Action == "off":
		tv := r.tv.Status
		if tv.reachable() || tv.condition("Reachable").Reason == "NoPowerStatus" {
			h.queue(r, "power", receipt{Power: "Read"}, a.PowerAsk)
			h.reading = h.pending["power"].ID
			h.until = time.Now().Add(3 * time.Second)
		} else {
			h.standby(r, "")
		}
	case h.reading != "":
		current := r.tv.Status.Commands["power"].ID
		result := r.tv.Status.Results["power"]
		switch {
		case current != h.reading && current != h.pending["power"].replaces:
			clearPower(h)
		case result.ID == h.reading && result.Result != "Started":
			clearPower(h)
			h.standby(r, result.Power)
		case !time.Now().Before(h.until):
			clearPower(h)
			h.standby(r, "")
		}
	case h.off:
	case !a.Awake && !a.Active:
		clearPower(h)
	case h.wake != nil:
		// The same wake covers another rise, ensure or Home until
		// we finish writing the TV request.
	case rises(a, before):
		h.startWake(r)
	case next(a.InputAsk, before.InputAsk):
		if h.waking(r) {
			return
		}
		if r.needsInput() {
			h.queue(r, "route", receipt{Input: r.input.Name, SoundMode: r.input.SoundMode}, a.InputAsk)
		}
		if a.InputAsk.Action == "show" && r.visible().Ready {
			h.queue(r, "show", receipt{Display: r.display.Name}, a.InputAsk)
		}
	}
}

func clearPower(h *history) {
	delete(h.pending, "power")
	delete(h.pending, "route")
	delete(h.pending, "show")
	h.wake = nil
	h.reading = ""
	h.until = time.Time{}
}

func (h *history) waking(r room) bool {
	for _, kind := range []string{"route", "power"} {
		if h.pending[kind].Power == "On" {
			return true
		}
		d := r.device(kind)
		c, res := d.Commands[kind], d.Results[kind]
		if c.Power == "On" && c.ID == h.sent[kind].ID && (res.ID != c.ID || res.Result == "Started") && fresh(c.At) {
			return true
		}
	}
	return false
}

func (r room) needsInput() bool {
	z := r.receiver.Status.Zones.Main
	return r.receiver.Status.reachable() && z.Power == "On" && z.Input != "" && z.Input != r.input.Name
}

func (r room) visibleClaim(claim string) string {
	for _, surface := range r.display.Status.Surfaces {
		if surface.Claim == claim && surface.Region != "" {
			return claim
		}
	}
	return ""
}

func (r room) visible() source {
	// Equipment can see playback lose its region before we do. Give it
	// the browser's claim while both surfaces still have a region.
	play := r.visibleClaim(r.screen.PlayClaim)
	idle := r.visibleClaim(r.screen.IdleClaim)
	if play == "" || play == idle {
		return source{Ready: idle != "", Claim: idle}
	}
	return source{Ready: true, Claim: play, AlternateClaim: idle}
}

func (h *history) standby(r room, power string) {
	if power == "" {
		power = r.tv.Status.Power
	}
	receiverOn := r.receiver.Status.reachable() && r.receiver.Status.Zones.Main.Power == "On"
	if power != "" && power != "On" && power != "ToOn" || power == "" && !receiverOn {
		return
	}
	request := r.control.Status.Player.PowerAsk
	if r.tv.Name != "" {
		h.queue(r, "power", receipt{Power: "Standby"}, request)
	}
	if receiverOn && r.receiver.Status.Capabilities.Standby {
		h.queue(r, "route", receipt{Power: "Standby"}, request)
	}
}
