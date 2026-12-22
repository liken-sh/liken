package main

// The pods of a deactivation. A mount whose pod was evicted a moment
// before the night ended can still park, once a new pod runs its driver.
// The kubelet does not start a deleted pod again, and the runner's steady
// loop has ended, so without this the park would fail, and so would
// every retry of it.

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// keepPodsToDeactivate creates the pods of a server again, while the
// deactivation of the server's devices runs: the server's own, and those
// of the devices that the session connected. keepConnections then
// connects the devices. The caller must call stop, which returns after
// the last create. For the observatory's server, the caller holds the
// site's lock.
func (r *runner) keepPodsToDeactivate(ctx context.Context, ref serverRef, owner observatory.ObjectMeta) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	kept := newReplacements(r.o.structure, true)
	var group sync.WaitGroup
	group.Go(func() {
		for ctx.Err() == nil {
			wake := r.o.structure.wait()
			if err := r.createMissingPods(ctx, kept, ref, owner); err != nil && ctx.Err() == nil && !errors.Is(err, errReplaceLater) {
				r.o.logf("Reservation %s: creating the pods of %s again: %v", r.name, ref, err)
			}
			select {
			case <-ctx.Done():
			case <-wake:
			}
		}
	})
	return func() {
		cancel()
		group.Wait()
	}
}

func (r *runner) createMissingPods(ctx context.Context, kept *replacements, ref serverRef, owner observatory.ObjectMeta) error {
	t := r.o.snapshot()
	devices := t.devicesOn(ref)
	var missing []*device
	for _, d := range driverDevices(devices) {
		if _, p, running := t.podOf(d); d.sessionConnected() && !deleting(d.object.Metadata) && (!running || p.ended()) {
			missing = append(missing, d)
		}
	}
	server, running := t.pods[ref.String()]
	if len(missing) == 0 && (running && !server.ended()) {
		return nil
	}
	if !anyConnected(devices) {
		return nil
	}
	created, later := r.o.ensureServer(ctx, nil, kept, ref, owner.UID, devices)
	if created {
		r.podCreatedToDeactivate(reference(ref.kind, owner), ref.String())
	}
	if later != nil && !errors.Is(later, errReplaceLater) {
		return later
	}
	started, err := r.o.startDevices(ctx, nil, kept, ref, missing)
	for _, d := range started {
		name, _ := objectName(d.kind, d.name())
		r.podCreatedToDeactivate(reference(d.kind, d.object.Metadata), name)
	}
	return errors.Join(later, err)
}

func anyConnected(devices []*device) bool {
	for _, d := range devices {
		if d.sessionConnected() {
			return true
		}
	}
	return false
}

func (r *runner) podCreatedToDeactivate(about events.ObjectReference, pod string) {
	r.o.recorder.Normal(about, reasonPodCreated, fmt.Sprintf("Created pod %s while Reservation %s is Deactivating", pod, r.name))
	r.o.logf("Reservation %s: created pod %s for %s %s to deactivate it", r.name, pod, about.Kind, about.Name)
}
