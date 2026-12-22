package main

// The pods of a Failed reservation. The dome can be open when an
// activation or a deactivation fails, and the closing triggers stay in
// force (closingtriggers.go). A dome whose pod was evicted then needs a
// new one, because a trigger without a driver closes nothing. The same
// goes for a mount that still has to park and for the weather station
// that says that it rains.

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// keepPodsWhileFailed creates the pods again that the reservation's
// session still needs, on each change of the cluster's state. The caller
// must call stop before it changes the session's record or runs a step,
// because a pod from the old record could otherwise start after that. stop
// returns after the last create.
func (r *runner) keepPodsWhileFailed(ctx context.Context) (stop func()) {
	session := r.status.Session
	if session == nil {
		return func() {}
	}
	telescope := serverRef{observatory.TelescopeKind, r.res.Spec.Telescope}
	site := serverRef{observatory.ObservatoryKind, session.Observatory}
	ctx, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	keep := func(ref serverRef, pass func(context.Context, *replacements, serverRef) error) {
		kept := newReplacements(r.o.structure, true)
		for ctx.Err() == nil {
			wake := r.o.structure.wait()
			if err := pass(ctx, kept, ref); err != nil && ctx.Err() == nil && !errors.Is(err, errReplaceLater) {
				r.o.logf("Reservation %s: creating the pods of %s again: %v", r.name, ref, err)
			}
			select {
			case <-ctx.Done():
			case <-wake:
			}
		}
	}
	// The mount must not wait for the site's lock, which another telescope
	// can hold for the whole of its StartSite step.
	group.Go(func() { keep(telescope, r.keepNeeded) })
	group.Go(func() { keep(site, r.keepNeededOfSite) })
	return func() {
		cancel()
		group.Wait()
	}
}

// neededOn returns the devices on ref that the reservation still wants
// connected (keepers), which are also those whose closing triggers are in
// force. It leaves out what a step of the deactivation disconnected,
// stopped, or switched off, because a new pod would start the driver of a
// device that has no power.
func (r *runner) neededOn(t *tree, ref serverRef) []*device {
	res, ok := t.reservations[r.name]
	if !ok {
		return nil
	}
	var out []*device
	for _, d := range t.sessionDevices(ref) {
		if slices.Contains(t.keepers(d), res) {
			out = append(out, d)
		}
	}
	return out
}

func (r *runner) keepNeeded(ctx context.Context, kept *replacements, ref serverRef) error {
	t := r.o.snapshot()
	owner, ok := t.ownerMeta(ref)
	if !ok {
		return nil
	}
	return r.createMissingPods(ctx, kept, ref, owner, r.neededOn(t, ref), observatory.ReservationFailed)
}

// keepNeededOfSite takes the site's lock only while a pod is missing,
// because the runners of the other telescopes need it to start and to stop
// the observatory.
func (r *runner) keepNeededOfSite(ctx context.Context, kept *replacements, site serverRef) error {
	t := r.o.snapshot()
	if _, some := t.missingPods(site, r.neededOn(t, site)); !some {
		return nil
	}
	lock := r.o.siteLock(site.name)
	if err := lock.acquire(ctx); err != nil {
		return err
	}
	defer lock.release()
	return r.keepNeeded(ctx, kept, site)
}

// ownerMeta returns the metadata of the object that owns a server.
func (t *tree) ownerMeta(ref serverRef) (observatory.ObjectMeta, bool) {
	if ref.kind == observatory.ObservatoryKind {
		if site, ok := t.observatories[ref.name]; ok {
			return site.Metadata, true
		}
		return observatory.ObjectMeta{}, false
	}
	if telescope, ok := t.telescopes[ref.name]; ok {
		return telescope.Metadata, true
	}
	return observatory.ObjectMeta{}, false
}
