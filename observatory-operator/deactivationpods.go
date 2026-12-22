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
			t := r.o.snapshot()
			if err := r.createMissingPods(ctx, kept, ref, owner, t.sessionDevices(ref), observatory.ReservationDeactivating); err != nil && ctx.Err() == nil && !errors.Is(err, errReplaceLater) {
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

// sessionDevices returns the devices on ref that the session connected.
func (t *tree) sessionDevices(ref serverRef) []*device {
	var out []*device
	for _, d := range t.devicesOn(ref) {
		if d.sessionConnected() {
			out = append(out, d)
		}
	}
	return out
}

// missingPods returns those of the devices whose driver has no running
// pod, and whether some pod is missing, the server's own included.
func (t *tree) missingPods(ref serverRef, devices []*device) (missing []*device, some bool) {
	for _, d := range driverDevices(devices) {
		if _, p, running := t.podOf(d); !deleting(d.object.Metadata) && (!running || p.ended()) {
			missing = append(missing, d)
		}
	}
	server, running := t.pods[ref.String()]
	return missing, len(devices) > 0 && (len(missing) > 0 || !running || server.ended())
}

// createMissingPods creates the pods of the server and of those devices
// that have none. phase is the reservation's, for the Events.
func (r *runner) createMissingPods(ctx context.Context, kept *replacements, ref serverRef, owner observatory.ObjectMeta, devices []*device, phase observatory.ReservationPhase) error {
	t := r.o.snapshot()
	missing, some := t.missingPods(ref, devices)
	if !some {
		return nil
	}
	created, later := r.o.ensureServer(ctx, nil, kept, ref, owner.UID, t.devicesOn(ref))
	if created {
		r.podCreatedAgain(reference(ref.kind, owner), ref.String(), phase)
	}
	if later != nil && !errors.Is(later, errReplaceLater) {
		return later
	}
	started, err := r.o.startDevices(ctx, nil, kept, ref, missing)
	for _, d := range started {
		name, _ := objectName(d.kind, d.name())
		r.podCreatedAgain(reference(d.kind, d.object.Metadata), name, phase)
	}
	return errors.Join(later, err)
}

func (r *runner) podCreatedAgain(about events.ObjectReference, pod string, phase observatory.ReservationPhase) {
	r.o.recorder.Normal(about, reasonPodCreated, fmt.Sprintf("Created pod %s while Reservation %s is %s", pod, r.name, phase))
	r.o.logf("Reservation %s: created pod %s for %s %s, because its session still needs it", r.name, pod, about.Kind, about.Name)
}
