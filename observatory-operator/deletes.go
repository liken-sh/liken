package main

// When a person deletes a device while a reservation is Ready, the
// device leaves its server at once (tree.server), and the runner
// releases it the way the reservation's release would:
//
//   - The device runs its deactivation through its driver, while its
//     parent is Active (leaves.go).
//   - The runner stops the device's driver on the running server
//     (serverdrivers.go) and posts an Event on the Telescope or the
//     Observatory. The other devices on the server stay connected.
//   - The runner deletes the device's pod, Service, and claim. Without
//     this, the pod would run and the claim would hold the hardware
//     until the StopDevices step of deactivation.
//   - The runner switches off the output in the device's spec.power,
//     unless another device still draws from it (tree.draws). The
//     PowerOff step cannot do it, because once the pod is gone nothing
//     places the device on the server, and PowerOff does not find it.
//
// A device that a retry's new record (retryrecords.go) leaves out
// leaves the session the same way, at the retry. A device deleted while
// the reservation is activating or Failed keeps its pod until the
// retry, until the reservation is Ready, or until the release.

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// strayLimit is the deadline for the pods of devices that left a server
// to stop. It equals the deadline of the StopDevices step.
const strayLimit = 2 * time.Minute

// reasonPodDeleted is the reason of the Event that removeStrays posts on
// a device when it deletes the device's pod.
const reasonPodDeleted = "PodDeleted"

// strays returns the device pods that have a server's label although
// the server no longer runs their device, because a person deleted it
// or a retry's new record left it out. It maps each device key, such
// as Focuser/east, to the pod's name.
func strays(t *tree, ref serverRef) map[string]string {
	on := map[string]bool{}
	for _, d := range t.devicesOn(ref) {
		on[d.key()] = true
	}
	out := map[string]string{}
	for name, p := range t.pods {
		l := p.Metadata.Labels
		if key := l[labelKind] + "/" + l[labelResource]; l[labelRole] == roleDevice && l[labelServer] == ref.String() && !on[key] {
			out[key] = name
		}
	}
	return out
}

// stray is a pod that left a server: the server and the device that it
// ran for. device is nil when the device's object is already gone.
type stray struct {
	uid    string
	ref    serverRef
	device *device
}

// leavingPods holds, by name, the pods that left a server and that may
// not have stopped yet. The runners of an observatory's telescopes share
// it, so the one that first sees that a pod is gone finishes it, and
// posts its Event once. The operator only caches here what the pods
// show: a new operator process finds the pods that still terminate, and
// PowerOff switches off the output of one that it missed.
type leavingPods struct {
	mu   sync.Mutex
	pods map[string]stray
}

func (l *leavingPods) add(name string, s stray) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pods == nil {
		l.pods = map[string]stray{}
	}
	if _, known := l.pods[name]; !known {
		l.pods[name] = s
	}
}

// take removes and returns the pods of one server that are gone in t,
// and returns the names of those that still stop.
func (l *leavingPods) take(t *tree, ref serverRef) (gone map[string]stray, stopping []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	gone = map[string]stray{}
	for _, name := range slices.Sorted(maps.Keys(l.pods)) {
		s := l.pods[name]
		if s.ref != ref {
			continue
		}
		if p, exists := t.pods[name]; exists && p.Metadata.UID == s.uid {
			stopping = append(stopping, name)
			continue
		}
		gone[name] = s
		delete(l.pods, name)
	}
	return gone, stopping
}

// forget drops the pods of the servers that no reservation holds, whose
// release has stopped them.
func (l *leavingPods) forget(held map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	maps.DeleteFunc(l.pods, func(_ string, s stray) bool { return !held[s.ref.String()] })
}

// removeStrays deletes the pod, Service, and claim of each device that
// a server no longer runs. Once the pod is gone, it switches off the
// device's output and posts an Event on the device. A deleted device
// exists until the supervisor removes its finalizer, after its pod is
// gone (finalizers.go). from is the tree that placed the device on the
// server, whose spec of the device has the output that the session
// switched on: t itself after a delete, and the tree of the old record
// after a retry.
//
// With later, the runner of a Ready reservation does not wait for the
// pods, because it can hold the site's lock, and the pod of a lost node
// never stops. removeStrays then returns errReplaceLater, and the pass
// that the pod watch wakes finishes the pods that are gone.
func (r *runner) removeStrays(ctx context.Context, t, from *tree, ref serverRef, later bool) error {
	left := strays(t, ref)
	for key, name := range left {
		d, _ := from.deviceByKey(key)
		r.o.leaving.add(name, stray{uid: t.pods[name].Metadata.UID, ref: ref, device: d})
	}
	selected := func(l map[string]string) bool {
		_, stray := left[l[labelKind]+"/"+l[labelResource]]
		return stray && l[labelRole] == roleDevice && l[labelServer] == ref.String()
	}
	ctx, cancel := context.WithTimeout(ctx, strayLimit)
	defer cancel()
	switch {
	case len(left) == 0:
	case later:
		if err := r.o.deleteSelected(ctx, nil, r.o.snapshot(), selected); err != nil {
			return err
		}
	default:
		if _, err := r.o.stopPods(ctx, nil, selected); err != nil {
			return err
		}
	}
	now := r.o.snapshot()
	gone, stopping := r.o.leaving.take(now, ref)
	for _, name := range slices.Sorted(maps.Keys(gone)) {
		if d := gone[name].device; d != nil {
			r.strayStopped(ctx, now, name, d)
		}
	}
	if later && len(stopping) > 0 {
		return fmt.Errorf("%w: waiting for pods %s to stop", errReplaceLater, strings.Join(stopping, ", "))
	}
	return nil
}

// strayStopped switches off the output of a device whose pod is gone,
// and posts the Event that says so.
func (r *runner) strayStopped(ctx context.Context, now *tree, pod string, d *device) {
	because := fmt.Sprintf("the %s was deleted while Reservation %s is %s", d.kind.Name, r.name, r.status.Phase)
	if !deleting(d.object.Metadata) {
		because = fmt.Sprintf("the retry of Reservation %s recorded a spec that takes the %s out of its session", r.name, d.kind.Name)
	}
	message := fmt.Sprintf("Deleted pod %s because %s", pod, because)
	notes, err := r.o.setOutputs(ctx, now, now.unpowered([]*device{d}, serverRef{}), false)
	if err != nil {
		r.o.logf("Reservation %s: switching off the output of %s: %v", r.name, d.key(), err)
	}
	if len(notes) > 0 {
		message += ". " + sentence(strings.Join(notes, ", "))
	}
	r.o.recorder.Normal(reference(d.kind, d.object.Metadata), reasonPodDeleted, message)
	r.o.logf("Reservation %s: deleted pod %s of %s because %s", r.name, pod, d.key(), because)
}
