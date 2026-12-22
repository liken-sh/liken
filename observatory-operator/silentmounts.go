package main

// The park locks (locks.go) keep the dome open while a mount reports
// that it is unparked. A mount whose driver reports no park state can be
// in any position, so it also keeps the dome open. When the last thing
// that it reported was that it is not parked (parkReports), only the
// mount's next park frees the dome. Otherwise one of these does:
//
//   - The session never connected the mount, so the session never moved
//     it. A telescope that waits in Requires, or whose mount's pod never
//     started, is such a case.
//   - The mount's own deactivation parked it: the action `state: Parked`
//     is Done, or the mount reported that it was parked after the step
//     ended. The end of the reservation's Deactivation step alone says
//     less, because a step can end while the mount's park was Skipped.
//   - The mount's deactivation ended and has no `state: Parked`. Its
//     owner leaves it where it is on purpose.
//
// A mount that a person deletes during the session runs its deactivation
// and loses its driver (leaves.go). When its park did not end Done, the
// operator keeps the mount's finalizer, so the object stays in the lock
// also after its reservation is gone. A person who has parked the mount
// removes the finalizer.

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// parkAction is how a run records the action that parks a mount or a dome.
var parkAction = action{State: string(observatory.StateParked)}.String()

// silentMountLocks reports whether a mount that reports no park state
// keeps the domes of its observatory open. res is the reservation that
// holds the mount's telescope, or nil when no reservation does.
func (o *operator) silentMountLocks(t *tree, res *observatory.Reservation, d *device) bool {
	if o.leftUnparked(d) {
		return true
	}
	park, asked := o.sessionPark(res, d)
	switch {
	case res == nil:
		// The session's record went away with the reservation, so only
		// the mount's own runs are left. Its deactivation skips the park
		// only of a mount that the session never connected.
		return asked && !ended(park)
	case !d.touched(t):
		return false
	case deactivationEnded(res) && o.parks.get(recordKey(d.kind, d.object.Metadata)) == observatory.StateParked:
		// The mount's own report counts for more than its run. An
		// operator that stopped before it stored the end of the run
		// leaves the run unfinished for good.
		return false
	case asked:
		return park != observatory.StepDone
	}
	return !deactivationEnded(res) || asksToPark(d)
}

// leftUnparked reports whether the mount's last report, in any session,
// was that it is not parked. A mount whose deactivation has no `state:
// Parked` is left out, because its owner leaves it where it is on
// purpose.
func (o *operator) leftUnparked(d *device) bool {
	return asksToPark(d) && o.parks.get(recordKey(d.kind, d.object.Metadata)) == observatory.StateUnparked
}

// parkReports holds the last park state that each mount reported, keyed
// by recordKey. The status writer copies it to the Mount's
// status.lastPark, and a new operator reads it from there, because a
// mount's driver stops with its session and then reports nothing. The
// runs of the mount's procedures can't take its place: another INDI
// client can unpark a mount after its park ended Done.
type parkReports struct {
	mu   sync.Mutex
	last map[string]observatory.ParkState
}

func (p *parkReports) get(key string) observatory.ParkState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last[key]
}

// load reads the stored reports. A report that arrived before it is
// newer.
func (p *parkReports) load(t *tree) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range t.devices {
		key := recordKey(d.kind, d.object.Metadata)
		if _, known := p.last[key]; !known && d.object.Status.LastPark != "" {
			p.last[key] = d.object.Status.LastPark
		}
	}
}

func (p *parkReports) forget(snapshot func() *tree) {
	p.mu.Lock()
	defer p.mu.Unlock()
	live := map[string]bool{}
	for _, d := range snapshot().devices {
		live[recordKey(d.kind, d.object.Metadata)] = true
	}
	maps.DeleteFunc(p.last, func(key string, _ observatory.ParkState) bool { return !live[key] })
}

// readParks records the park state of each mount that reports one. A
// mount that moves counts as unparked, because it can stop anywhere.
// Every mount with a driver counts, also one whose reservation is gone.
func (o *operator) readParks(t *tree) {
	for _, d := range t.devices {
		if d.kind != observatory.MountKind {
			continue
		}
		on, running := t.runningOn(d)
		if !running {
			continue
		}
		for _, h := range o.handlesOf(t, on, []*device{d}) {
			p, ok := h.client().Property(h.name, "TELESCOPE_PARK")
			if !ok {
				continue
			}
			state := observatory.StateUnparked
			if parkedMember(p, "PARK") {
				state = observatory.StateParked
			}
			o.parks.mu.Lock()
			o.parks.last[recordKey(d.kind, d.object.Metadata)] = state
			o.parks.mu.Unlock()
		}
	}
}

// storeParks waits until the API server has the last park state of each
// mount among the handles. The mounts disconnect next, and an operator
// that starts after that can read the state only from the status. The
// wait has a limit, because a state that is not stored only keeps the
// dome open.
func (o *operator) storeParks(ctx context.Context, report func(string), handles []handle) {
	o.readParks(o.snapshot())
	ctx, cancel := context.WithTimeout(ctx, settleWait)
	defer cancel()
	for _, h := range handles {
		if h.d.kind != observatory.MountKind {
			continue
		}
		last := o.parks.get(recordKey(h.d.kind, h.d.object.Metadata))
		err := o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
			d, ok := t.device(h.d.kind, h.d.name())
			return !ok || d.object.Status.LastPark == last, "waiting for the status of " + h.String() + " to say " + string(last), nil
		})
		if err != nil {
			o.logf("storing the park state of %s: %v", h, err)
		}
	}
}

// mountsParked returns an error when a mount that its deactivation parks
// is not parked. The telescope disconnects next, then its drivers stop
// and its power goes off. Nobody can park the mount through INDI after
// that, and the dome can't close over it. So the step fails while the
// mount still has its connection and its power, and a person parks it.
//
// handles are the telescope's connected devices. A mount that is not
// among them counts by its last report. A mount that never served its
// kind in the session has not moved in it, so its silence is no reason to
// keep the telescope.
func (r *runner) mountsParked(handles []handle) error {
	t := r.o.snapshot()
	_, _, devices, err := r.telescope(t)
	if err != nil {
		return nil
	}
	for _, d := range devices {
		if d.kind != observatory.MountKind || !asksToPark(d) || !d.touched(t) {
			continue
		}
		why := ""
		i := slices.IndexFunc(handles, func(h handle) bool { return h.d.key() == d.key() })
		if i < 0 {
			if r.o.leftUnparked(d) {
				why = "is not connected, and its last report was that it is unparked: check its driver, park it"
			}
		} else if p, ok := handles[i].client().Property(handles[i].name, "TELESCOPE_PARK"); ok && !parkedMember(p, "PARK") {
			why = "is unparked, so it stays connected: park it, for example in KStars"
		} else if !ok && (d.sessionServed() || r.o.leftUnparked(d)) {
			why = "reports no park state, so it stays connected: check that it is parked and that its driver defines TELESCOPE_PARK"
		}
		if why != "" {
			return fmt.Errorf("%s %s %s, and then retry with the annotation %s=1", d.kind.Name, d.name(), why, annotationRetry)
		}
	}
	return nil
}

// howToFreeTheDome says what ends the lock of a mount whose driver has
// stopped and does not start again by itself. It returns "" for a mount
// that a reservation holds, because the reservation's own step says what
// to do (mountsParked).
func howToFreeTheDome(telescope string, res *observatory.Reservation, d *device) string {
	switch {
	case deleting(d.object.Metadata):
		return " (its driver stopped before the mount parked: park it by hand, and then remove the finalizer " + observatory.Finalizer + " from it)"
	case res == nil:
		return " (its reservation went away before the mount parked: reserve Telescope " + telescope + " again and end the reservation, and the mount parks)"
	}
	return ""
}

// touched reports whether the session connected the mount. A driver that
// runs for a mount outside of any record belongs to an older record of
// the session (retryrecords.go), so it counts as connected.
func (d *device) touched(t *tree) bool {
	if d.record != nil {
		return d.record.Connected
	}
	_, running := t.runningOn(d)
	return running
}

// sessionPark returns the state of the action `state: Parked` in the
// mount's deactivation run, and false when no run of the session has
// that action. A run that began before the session took the telescope
// belongs to an earlier night. With no reservation, the last run counts.
func (o *operator) sessionPark(res *observatory.Reservation, d *device) (observatory.StepState, bool) {
	run, ok := o.runs.get(recordKey(d.kind, d.object.Metadata), observatory.TriggerDeactivation)
	if !ok {
		return "", false
	}
	if res != nil {
		took := findStep(res.Status.Steps, observatory.StepWait)
		if took == nil || took.StopTime == nil || run.Since == nil || run.Since.Before(*took.StopTime) {
			return "", false
		}
	}
	for _, a := range run.Actions {
		if a.Action == parkAction {
			return a.State, true
		}
	}
	return "", false
}

func deactivationEnded(res *observatory.Reservation) bool {
	s := findStep(res.Status.Steps, observatory.StepDeactivation)
	return s != nil && ended(s.State)
}

// asksToPark reports whether the mount's deactivation parks it.
func asksToPark(d *device) bool {
	return slices.ContainsFunc(d.object.Spec.Deactivation, func(a action) bool { return a.State == string(observatory.StateParked) })
}

// silentMounts returns the mounts of a telescope whose driver does not
// run and which still count for the lock: each one that a person deleted
// and that its finalizer keeps, and each one that was left unparked.
func (o *operator) silentMounts(t *tree, telescope string) []*device {
	var out []*device
	for _, d := range t.devices {
		if d.kind != observatory.MountKind || d.object.Spec.Telescope != telescope || !(deleting(d.object.Metadata) || o.leftUnparked(d)) {
			continue
		}
		if _, running := t.runningOn(d); !running {
			out = append(out, d)
		}
	}
	return out
}

// keepsFinalizer reports whether a mount must keep its finalizer,
// because its driver stopped before it parked and a dome of its
// observatory can close on it. Without the finalizer, a person who
// deletes the Mount would free the dome.
func (o *operator) keepsFinalizer(t *tree, d *device) bool {
	telescope, ok := t.telescopes[d.object.Spec.Telescope]
	if !ok || !slices.Contains(o.silentMounts(t, telescope.Metadata.Name), d) {
		return false
	}
	site, ok := t.observatories[telescope.Spec.Observatory]
	if !ok || len(domesOf(t, site)) == 0 {
		return false
	}
	holder, _ := o.claims.holderOf(telescope.Metadata.Name)
	return o.silentMountLocks(t, t.reservations[holder], d)
}
