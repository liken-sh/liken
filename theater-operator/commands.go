package main

import (
	"errors"
	"log/slog"
	"reflect"
	"sync"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

func null(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (c command) patch(kind string) any {
	body := fields{"id": c.ID, "at": c.At}
	switch kind {
	case "route":
		body["power"] = null(c.Power)
		body["input"] = null(c.Input)
		body["soundMode"] = null(c.SoundMode)
	case "power":
		body["power"] = c.Power
		body["display"] = null(c.Display)
	case "show":
		body["display"] = c.Display
	case "volume":
		body["level"] = c.level
		body["mute"] = c.mute
	}
	return body
}

func (h *history) done(kind string) {
	delete(h.pending, kind)
	if kind == "power" {
		h.wake = nil
	}
}

func (p playerReport) dark() bool {
	return p.Power == "Off" || !p.Active && !p.Awake
}

func (h *history) changes(r room) (fields, fields) {
	if h.wake != nil {
		h.advanceWake(r)
	}
	receiver, tv := fields{}, fields{}
	dark := r.control.Status.Player.dark()
	if dark {
		if r.receiver.Status.Commands["route"].Power != "Standby" {
			receiver = r.cancel(r.receiver.Status.Device, "route")
		}
		tv = r.cancel(r.tv.Status.Device, "show")
		if r.tv.Status.Commands["power"].Power == "On" {
			tv = r.cancel(r.tv.Status.Device, "power", "show")
		}
	}
	if r.tv.Name != "" && h.reading == "" {
		desired := source{}
		if !dark {
			desired = r.visible()
		}
		if got, ok := r.tv.Status.Sources[r.display.Name]; !ok || got != desired {
			tv["sources"] = fields{r.display.Name: fields{
				"ready":          desired.Ready,
				"claim":          null(desired.Claim),
				"alternateClaim": null(desired.AlternateClaim),
			}}
		}
	}
	for kind, c := range h.pending {
		current := r.device(kind).Commands[kind].ID
		switch {
		case current == c.ID:
			// A response can be lost even though the API server applied
			// the patch. Keep the ID for the result, never send it again.
			h.sent[kind] = c.receipt
			h.done(kind)
		case current != c.replaces || !fresh(c.At),
			kind == "route" && c.Power == "" && !r.needsInput(),
			kind == "show" && !r.visible().Ready,
			kind == "volume" && !r.acceptsLevel(c.level):
			h.done(kind)
		case kind == "route" || kind == "volume":
			putCommand(receiver, kind, c.patch(kind))
		default:
			putCommand(tv, kind, c.patch(kind))
		}
	}
	return receiver, tv
}

// A delayed watch event might still show the old session, an unclaimed
// room, or an old press. Readiness and provider reports can trigger
// actions too, so check ownership before publishing any of them.
func (o *operator) current(r room) error {
	// A held key can change the target every 100 ms. Check the room
	// and its five references together so six round trips don't put
	// the decision behind the next press. Finish all reads before
	// writing or letting the next snapshot forget memo entries.
	refs := [...]struct {
		kind string
		meta Metadata
	}{
		{"players", r.player.Metadata},
		{"playercontrols", r.control.Metadata},
		{"displays", r.display.Metadata},
		{"receivers", r.receiver.Metadata},
		{"televisions", r.tv.Metadata},
	}
	var reads sync.WaitGroup
	var failures [len(refs) + 1]error
	var watched [len(refs)]string
	owner := o.watches["theaters"].watchedVersion(r.key())
	reads.Go(func() { failures[0] = o.currentOwner(r) })
	for i, ref := range refs {
		if ref.meta.UID == "" {
			continue
		}
		m := ref.meta
		c := o.watches[ref.kind]
		watched[i] = c.watchedVersion(m.key())
		reads.Go(func() {
			latest, err := memo.ReadFresh[object[struct{}, struct{}]](o.client, c.versions, m.key(), c.path(m.key()))
			if err == nil && latest.ResourceVersion != m.ResourceVersion {
				err = apiclient.ErrConflict
			}
			failures[i+1] = err
		})
	}
	reads.Wait()
	if err := errors.Join(failures[:]...); err != nil {
		return err
	}
	// The player can withdraw a press after its GET returns while
	// another read is still in flight. An unchanged watch may lag a
	// fresh read, but a new version calls for another decision.
	for i, ref := range refs {
		if ref.meta.UID != "" && o.watches[ref.kind].changedSince(ref.meta, watched[i]) {
			return apiclient.ErrConflict
		}
	}
	if o.gap.Load() || o.watches["theaters"].changedSince(r.Metadata, owner) {
		return apiclient.ErrConflict
	}
	return nil
}

func (o *operator) currentOwner(r room) error {
	c := o.watches["theaters"]
	list, err := memo.ReadList[theater](o.client, c.versions, c.path(""))
	if err != nil {
		return err
	}
	s := cluster{rooms: map[string]theater{}}
	for _, t := range list {
		s.rooms[t.key()] = t
	}
	if s.rooms[r.key()].ResourceVersion != r.ResourceVersion || r.conflict(s) != "" {
		return apiclient.ErrConflict
	}
	return nil
}

func (o *operator) act(r room, h *history, status *theaterStatus) error {
	o.decide(r, h)
	receiver, tv := h.changes(r)
	report := provider{Session: r.control.Status.Player.Session, Lease: o.lease, Volume: r.volume, ScreenAsk: h.screenAsk, InputSelected: r.receiver.Status.reachable() && r.receiver.Status.Zones.Main.Input == r.input.Name}
	publish := !reflect.DeepEqual(&report, r.control.Status.Provider)
	if len(receiver) > 0 || len(tv) > 0 || publish {
		if err := o.current(r); err != nil {
			return err
		}
		// A press can expire while we check ownership.
		if len(h.pending) > 0 {
			receiver, tv = h.changes(r)
		}
	}
	aerr := o.device("receivers", r.receiver.Metadata, receiver)
	if aerr != nil && h.wake != nil {
		// The receiver may have changed inputs since the preflight.
		// Check the route again before waking the TV.
		return aerr
	}
	terr := o.device("televisions", r.tv.Metadata, tv)
	for kind, c := range h.pending {
		failed := terr
		if kind == "route" || kind == "volume" {
			failed = aerr
		}
		if failed == nil {
			slog.Info("Requested equipment command", "theater", r.key(), "command", kind, "id", c.ID)
			h.sent[kind] = c.receipt
			h.done(kind)
		}
	}
	if err := errors.Join(aerr, terr); err != nil {
		return err
	}
	if status.Commands == nil {
		status.Commands = map[string]receipt{}
	}
	for kind, c := range h.sent {
		status.Commands[kind] = c
	}
	for kind, c := range status.Commands {
		result := r.device(kind).Results[kind]
		if result.ID == c.ID {
			if r.Status.Commands[kind].Result != result.Result {
				slog.Info("Equipment reported command result", "theater", r.key(), "id", result.ID, "result", result.Result, "reason", result.Reason)
			}
			c.Result, c.Reason = result.Result, result.Reason
			status.Commands[kind] = c
			h.sent[kind] = c
		}
	}
	if publish {
		return o.patch("playercontrols", r.control.Metadata, "/status", fields{"status": fields{"provider": report}})
	}
	return nil
}
