package main

// While a reservation is Ready, its runner keeps the telescope as the
// session's steps set it up, until the reservation ends:
//
//   - It creates each pod again that is gone, such as one that a
//     node's eviction deleted, and posts an Event for each pod that it
//     creates (recordPod). When a person deletes a device, it stops the
//     device's driver on the running server (serverdrivers.go) and
//     deletes the device's pod (deletes.go). A device created during
//     the session waits for the next session (tree.server).
//     None of this waits for a pod that is terminating.
//   - It keeps the telescope's guider running (guidersteady.go).
//
// All of it ends at once at spec.end and at a delete. The connections to
// the devices are kept in every phase, so connections.go keeps them.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// steady runs the loop described at the top of the file until the
// reservation ends or is deleted. It runs a pass each time the tree
// changes or a server's drivers do.
func (r *runner) steady(ctx context.Context) {
	// The work of a pass runs under a context that ends with the
	// reservation, so spec.end and a delete never wait for a device that
	// does not answer or for a device that is deactivating. The cause
	// tells a run that this cut off why it stopped (runAction).
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go r.cancelOnEnding(ctx, cancel)
	// lastInputs is the podInputs of the last keepPods that succeeded.
	lastInputs := ""
	// kept holds the replacements of the pods that the kubelet ended.
	// Its timer notifies structure, which this loop waits on, so the wait
	// for a pod's replacement is a deadline of the loop and holds no
	// lock. A pod that is terminating holds none either: the pod watch
	// notifies structure when the pod is gone. A keepPods that returns
	// errReplaceLater does not set lastInputs, so the next pass runs
	// keepPods again.
	r.kept = newReplacements(r.o.structure, true)
	for ctx.Err() == nil {
		// Get the channel before reading any state, so a change during
		// this pass ends the next wait at once.
		wake := r.o.structure.wait()
		if !r.refresh() || ending(r.o.snapshot(), r.res, time.Now()) {
			return
		}
		r.observe(ctx)
		t := r.o.snapshot()
		ref, telescope, devices, err := r.telescope(t)
		if err != nil {
			r.waitForChange(ctx, wake)
			continue
		}
		site := serverRef{observatory.ObservatoryKind, telescope.Spec.Observatory}
		if inputs := podInputs(t, ref, telescope); inputs != lastInputs {
			if err := r.keepPods(ctx, t, ref, telescope, devices); err != nil {
				r.o.logf("keeping the pods of %s: %v", ref, err)
			} else {
				lastInputs = inputs
			}
		}
		r.keepGuider(ctx, r.o.snapshot(), ref, telescope)
		for _, s := range []serverRef{ref, site} {
			r.checkInterfaces(ctx, t, s)
		}
		r.waitForChange(ctx, wake)
	}
}

// waitForChange waits until the tree changes, spec.end passes, or ctx
// ends. It sets the timer only while spec.end is in the future. A timer
// for a past time fires at once, so a runner that retries a failed
// step after spec.end would spin.
func (r *runner) waitForChange(ctx context.Context, wake <-chan struct{}) {
	var end <-chan time.Time
	if r.res.Spec.End != nil && time.Now().Before(*r.res.Spec.End) {
		timer := time.NewTimer(time.Until(*r.res.Spec.End))
		defer timer.Stop()
		end = timer.C
	}
	select {
	case <-ctx.Done():
	case <-wake:
	case <-end:
	}
}

// keepPods runs keepServer for the telescope's server, and then for its
// observatory's server under the site's lock, because the runners of
// several telescopes share that server. When the observatory has no
// devices and no server pod, it only removes stray objects.
func (r *runner) keepPods(ctx context.Context, t *tree, ref serverRef, telescope *observatory.Telescope, devices []*device) error {
	later := r.keepServer(ctx, t, ref, telescope.Metadata, devices)
	if later != nil && !errors.Is(later, errReplaceLater) {
		return later
	}
	site, ok := t.observatories[telescope.Spec.Observatory]
	if !ok {
		return nil
	}
	siteRef := serverRef{observatory.ObservatoryKind, site.Metadata.Name}
	lock := r.o.siteLock(site.Metadata.Name)
	if err := lock.acquire(ctx); err != nil {
		return err
	}
	defer lock.release()
	// The runner of another telescope can have stopped a deleted device
	// while this one waited for the lock. From the older tree, this one
	// would start the driver again, and the next stop would wait for a
	// driver that has already gone.
	t = r.o.snapshot()
	siteDevices := t.devicesOn(siteRef)
	if _, running := t.pods[siteRef.String()]; len(siteDevices) == 0 && !running {
		return errors.Join(later, r.removeStrays(ctx, t, t, siteRef, true))
	}
	return errors.Join(later, r.keepServer(ctx, t, siteRef, site.Metadata, siteDevices))
}

// keepServer creates the server's pod and each device's pod when they
// are gone, and releases the devices that left the server
// (releaseLeft). It connects no device and switches no output on,
// because a new pod's driver takes a while to define its device.
// keepConnections does both when it has.
func (r *runner) keepServer(ctx context.Context, t *tree, ref serverRef, owner observatory.ObjectMeta, devices []*device) error {
	about := reference(ref.kind, owner)
	// A pod that waits for its replacement (errReplaceLater) does not
	// hold up the other pods, and keepServer returns the error at the
	// end, so steady runs keepPods again when the wait ends.
	created, later := r.o.ensureServer(ctx, nil, r.kept, ref, owner.UID, devices)
	if created {
		r.recordServerPod(ref, owner)
	}
	if later != nil && !errors.Is(later, errReplaceLater) {
		return later
	}
	started, err := r.o.startDevices(ctx, nil, r.kept, ref, devices)
	for _, d := range started {
		name, _ := objectName(d.kind, d.name())
		r.recordPod(reference(d.kind, d.object.Metadata), name, "")
	}
	if err != nil && !errors.Is(err, errReplaceLater) {
		return err
	}
	return errors.Join(later, err, r.releaseLeft(ctx, t, t, ref, about, true))
}

// releaseLeft releases each device that the server still runs but that
// no longer belongs on it. leaveServed deactivates the served devices
// first, because their deactivation goes through the owner's driver.
// Then setDrivers stops the drivers of the devices that left, and
// removeStrays deletes their pods, so a driver stops before its pod is
// deleted. from is the tree that placed the devices on the server, and
// later returns errReplaceLater while a pod stops (removeStrays).
func (r *runner) releaseLeft(ctx context.Context, t, from *tree, ref serverRef, about events.ObjectReference, later bool) error {
	if err := r.leaveServed(ctx, t, ref); err != nil {
		return err
	}
	left, err := r.o.setDrivers(ctx, nil, ref, t.devicesOn(ref))
	r.recordDrivers(t, ref, about, left)
	if err != nil {
		return err
	}
	return r.removeStrays(ctx, t, from, ref, later)
}

// recordServerPod posts the Event for a new INDI server pod on the
// Telescope or Observatory that the server runs for.
func (r *runner) recordServerPod(ref serverRef, meta observatory.ObjectMeta) {
	r.recordPod(reference(ref.kind, meta), ref.String(), "Its drivers start disconnected, and the runner connects each device again")
}

// recordPod posts an Event on an object, and writes a log line, when
// the runner creates the object's pod while the reservation is Ready.
// The status shows a missing pod only until the pod is back, so the
// Event tells a person who runs `kubectl describe` later that the pod
// is new and started without the settings that the reservation's
// holder made. note, when not empty, is a second sentence with no
// period.
func (r *runner) recordPod(about events.ObjectReference, pod, note string) {
	message := fmt.Sprintf("Created pod %s while Reservation %s is Ready", pod, r.name)
	if note != "" {
		message += ". " + note
	}
	r.o.recorder.Normal(about, reasonPodCreated, message)
	r.o.logf("Reservation %s: created pod %s for %s %s", r.name, pod, about.Kind, about.Name)
}

const reasonPodCreated = "PodCreated"

// podInputs returns, as one string, everything that keepPods reads from
// a tree: the owners' UIDs, each device's key, UID, generation, and
// whether it guides, and the resourceVersion of each pod and Service.
// The runner wakes on every status write that the operator makes, and
// those writes do not change the string. While the string equals the
// one from the last keepPods that succeeded, the pods that keepPods
// would build are the pods that run, so the runner skips keepPods. That
// saves building every pod spec and sending a create for each
// ResourceClaimTemplate, which the API server refuses with 409.
func podInputs(t *tree, ref serverRef, telescope *observatory.Telescope) string {
	var b strings.Builder
	devices := func(server serverRef, owner string) {
		fmt.Fprintf(&b, "%s %s\n", server, owner)
		for _, d := range t.devicesOn(server) {
			fmt.Fprintf(&b, "%s %s %d %t\n", d.key(), d.object.Metadata.UID, d.object.Metadata.Generation, t.guides(server, d))
		}
	}
	devices(ref, telescope.Metadata.UID)
	if site, ok := t.observatories[telescope.Spec.Observatory]; ok {
		devices(serverRef{observatory.ObservatoryKind, site.Metadata.Name}, site.Metadata.UID)
	}
	for _, name := range slices.Sorted(maps.Keys(t.pods)) {
		fmt.Fprintf(&b, "pod %s %s\n", name, t.pods[name].Metadata.ResourceVersion)
	}
	for _, name := range slices.Sorted(maps.Keys(t.services)) {
		fmt.Fprintf(&b, "service %s %s\n", name, t.services[name].Metadata.ResourceVersion)
	}
	return b.String()
}
