package main

import (
	"errors"
	"maps"
	"slices"
	"time"
)

const finalizer = "theater.liken.sh/control"

func (o *operator) pass() (time.Time, error) {
	for _, watch := range o.watches {
		if !watch.current() {
			o.gap.Store(true)
			return time.Time{}, nil
		}
	}
	// During recovery the reflector can resume from a snapshot older
	// than a press. Adopt the current state before processing its backlog.
	if o.gap.Load() {
		// Revoke first. The senders trust their authority again as soon
		// as the gap is clear.
		o.volumes.each((*volumeSender).revoke)
	}
	fresh := o.gap.Swap(false)
	if fresh {
		o.rooms = map[string]*history{}
	}
	s, err := o.snapshot(fresh)
	if err != nil {
		o.gap.Store(true)
		return time.Time{}, err
	}
	var deadline time.Time
	active := map[string]*history{}
	for _, t := range s.rooms {
		r := s.resolve(t)
		h := o.rooms[t.UID]
		if h == nil {
			h = &history{}
		}
		active[t.UID] = h
		err = errors.Join(err, o.reconcile(s, r, h))
		deadline = earlier(deadline, h.deadline())
	}
	o.rooms = active
	o.volumes.keep(active)
	return deadline, err
}

func (o *operator) reconcile(s cluster, r room, h *history) error {
	validated := r.validate(s)
	status := r.Status
	bound := status.Binding != (binding{})
	hasFinalizer := slices.Contains(r.Finalizers, finalizer)
	waiting := validated.reason == "WaitingForPlayer" && r.awaitingGeneration()
	volume := o.volumes.room(r.theater)
	switch {
	case waiting:
		volume.pause()
	case !r.controls() || validated.reason != "" || !hasFinalizer || status.Binding != r.binding():
		volume.revoke()
	}
	h.rest = time.Time{}
	if waiting {
		clearPower(h)
		return o.report(r, status, validated)
	}
	if bound && (!r.controls() || validated.reason != "" || status.Binding != r.binding()) {
		*h = history{}
		keepSource := hasFinalizer && r.controls() && validated.reason == "" && r.samePicture()
		if keepSource {
			if err := o.current(r); err != nil {
				return err
			}
		}
		if err := o.release(s, r, volume, keepSource); err != nil {
			return err
		}
		status.Commands = nil
		if keepSource {
			// Keep the source owned through the session change. A deletion
			// between passes still needs the binding to withdraw it.
			status.Binding = r.binding()
			return o.advance(r, status, check{"Binding", "Adopting the new player session with the same visible source"})
		}
		status.Binding = binding{}
		return o.advance(r, status, check{"Releasing", "Control writes have stopped and the previous binding is clear"})
	}
	if !r.controls() && hasFinalizer {
		return o.finalize(r, false)
	}
	if !r.live() {
		return nil
	}
	z := r.receiver.Status.Zones.Main
	status.Observed = observations{z.Power, z.Input, r.tv.Status.Power, r.tv.Status.ActiveDisplay}
	if validated.reason != "" {
		status.Comparison = comparison{}
		*h = history{}
		return o.report(r, status, validated)
	}
	if !r.controls() {
		// A status conflict can leave the previous proposal in the API
		// after we have already recorded the new activity.
		h.proposal = h.observe(r)
		status.Comparison = h.proposal
		return o.report(r, status, check{"Observing", "Reporting proposed actions without controlling equipment"})
	}
	if !hasFinalizer {
		return o.finalize(r, true)
	}
	if !bound {
		status.Comparison = comparison{}
		status.Binding = r.binding()
		return o.advance(r, status, check{"Binding", "Recording the room's devices before publishing control"})
	}
	status.Commands = maps.Clone(status.Commands)
	o.grantVolume(r, volume)
	if err := o.act(r, h, volume, &status); err != nil {
		return err
	}
	return o.report(r, status, check{"Controlling", "The player and equipment have acknowledged control"})
}

func (o *operator) advance(r room, status theaterStatus, c check) error {
	if err := o.report(r, status, c); err != nil {
		return err
	}
	o.notify()
	return nil
}

func (o *operator) finalize(r room, add bool) error {
	list := slices.Clone(r.Finalizers)
	if add {
		list = append(list, finalizer)
	} else {
		list = slices.DeleteFunc(list, func(v string) bool { return v == finalizer })
	}
	if err := o.patch("theaters", r.Metadata, "", fields{"metadata": fields{"resourceVersion": r.ResourceVersion, "uid": r.UID, "finalizers": list}}); err != nil {
		return err
	}
	o.notify()
	return nil
}
