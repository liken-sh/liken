package main

// The park locks (locks.go) keep the dome open while a mount reports
// that it is unparked. For a mount whose driver reports no park state, the
// last report decides (parkReports). A mount that was parked frees the
// dome, because the machine of a mount can lose its power in the rain, and
// a roof that then stays open is the greater danger. Somebody can have
// moved the mount with its hand controller since, and the roof then closes
// over it. A mount that was not parked, or that moved, keeps the dome open
// until its next park.
//
// The last report counts only while nobody can read the mount's driver. A
// driver that is connected and defines no TELESCOPE_PARK can slew the mount
// all night without a word about it, so readParks then forgets that the
// mount was parked.
//
// A mount that never reported a park state, or whose report readParks
// forgot, can be in any position, so it keeps the dome open too, unless one
// of these is true:
//
//   - The session never connected the mount, so the session never moved
//     it. A telescope that waits in Requires, or whose mount's pod never
//     started, is such a case.
//   - The mount's own deactivation parked it: the action `state: Parked`
//     is Done. The end of the reservation's Deactivation step alone says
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
	"strings"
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
	if o.parks.get(recordKey(d.kind, d.object.Metadata)).state == observatory.StateParked {
		// Another client can have moved the mount while no operator ran.
		// Its driver says so once the operator has read it, and until then
		// only the park of this session counts.
		_, running := t.runningOn(d)
		return running && !o.read.Load() && park != observatory.StepDone
	}
	switch {
	case res == nil:
		// The session's record went away with the reservation, so only
		// the mount's own runs are left. Its deactivation skips the park
		// only of a mount that the session never connected.
		return asked && !ended(park)
	case !d.touched(t):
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
	return asksToPark(d) && o.parks.get(recordKey(d.kind, d.object.Metadata)).state == observatory.StateUnparked
}

// mountReport is where a mount last ran, and the last park state that it
// reported there. The state is "" until the mount reports one.
type mountReport struct {
	state       observatory.ParkState
	observatory string
}

// parkReports holds the last report of each mount, keyed by recordKey.
// The status writer copies it to the Mount's status.lastPark and
// status.lastObservatory, and a new operator reads it from there, because a
// mount's driver stops with its session and then reports nothing. The
// runs of the mount's procedures can't take its place: another INDI
// client can unpark a mount after its park ended Done.
type parkReports struct {
	// reading serializes readParks, which several goroutines call. Without
	// it, a slow call could replace a newer report with an older one.
	reading sync.Mutex

	mu   sync.Mutex
	last map[string]mountReport
}

func (p *parkReports) get(key string) mountReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last[key]
}

// load reads the stored reports, before readParks records any.
func (p *parkReports) load(t *tree) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range t.devices {
		if d.object.Status.LastObservatory != "" {
			p.last[recordKey(d.kind, d.object.Metadata)] = mountReport{d.object.Status.LastPark, d.object.Status.LastObservatory}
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
	maps.DeleteFunc(p.last, func(key string, _ mountReport) bool { return !live[key] })
}

// readParks records the observatory of each mount with a driver, also of
// one whose reservation is gone, and the park state of each that reports
// one. A mount that moves counts as unparked, because it can stop
// anywhere. So does a mount that still reports that it is parked while an
// unpark is on its way to it: its driver can end before it answers. A mount
// that is connected and reports no park state is no longer known to be
// parked. It stays unparked, because nothing says that it parked.
//
// The locks run before the stored reports are loaded. A mount whose driver
// is silent would then get a report with no park state, and the stored one
// would be lost.
func (o *operator) readParks(t *tree) {
	if !o.loaded.Load() {
		return
	}
	o.parks.reading.Lock()
	defer o.parks.reading.Unlock()
	for _, d := range t.devices {
		if d.kind != observatory.MountKind {
			continue
		}
		key := recordKey(d.kind, d.object.Metadata)
		last := o.parks.get(key)
		_, unparks := o.opening(t, d)
		unparks = unparks || o.stops.waitsToUnpark(key)
		if on, running := t.runningOn(d); running {
			last.observatory = t.startedAt(d, on, last.observatory)
			for _, h := range o.handlesOf(t, on, []*device{d}) {
				p, ok := h.client().Property(h.name, "TELESCOPE_PARK")
				if !ok {
					if h.connected() && last.state == observatory.StateParked {
						last.state = ""
					}
					continue
				}
				last.state = observatory.StateUnparked
				if parkedMember(p, "PARK") {
					last.state = observatory.StateParked
				}
			}
		}
		if unparks {
			last.state = observatory.StateUnparked
		}
		if last == (mountReport{}) {
			continue
		}
		o.parks.mu.Lock()
		o.parks.last[key] = last
		o.parks.mu.Unlock()
	}
}

// silentAndParked reports whether a mount reports no park state, and still
// doesn't keep the dome open.
func (o *operator) silentAndParked(t *tree, name string) bool {
	d, ok := t.device(observatory.MountKind, name)
	if !ok || o.silentMountLocks(t, o.holderOf(t, d), d) {
		return false
	}
	on, running := t.runningOn(d)
	return !running || !slices.ContainsFunc(o.handlesOf(t, on, []*device{d}), func(h handle) bool {
		_, reports := h.client().Property(h.name, "TELESCOPE_PARK")
		return reports
	})
}

// closedOver returns the end of the summary of a dome that has closed: the
// mounts that report that they are not parked, or "". A mount can go silent
// parked, and its driver can come back while the dome closes and say that
// somebody has moved it since. The dome goes on, because a move that turns
// round halfway can stop anywhere.
func (o *operator) closedOver(t *tree, site string) string {
	var names []string
	for _, d := range t.devices {
		on, running := t.runningOn(d)
		if d.kind != observatory.MountKind || !running || !o.runsAt(t, d, site) {
			continue
		}
		for _, h := range o.handlesOf(t, on, []*device{d}) {
			if p, ok := h.client().Property(h.name, "TELESCOPE_PARK"); ok && !parkedMember(p, "PARK") {
				names = append(names, h.String())
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	return ", but " + strings.Join(names, " and ") + " reported before the end that it is not parked, so look at the equipment before you move anything"
}

// waitsToUnpark reports whether the mount's driver can still answer an
// unpark that a run gave up on.
func (s *moveStops) waitsToUnpark(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	unpark := interfaces[observatory.MountKind].states[string(observatory.StateUnparked)]
	change := s.unanswered[key][unpark.property]
	if change == nil || change.to != unpark.member {
		return false
	}
	_, waiting := change.client.Unanswered(change.sent)
	return waiting
}

// startedAt returns the observatory where a mount's driver started. The
// driver's pod says it. The Telescope can't: a person can edit or delete it
// while the driver runs, and once the reservation is gone, no record holds
// the old spec. before is the answer so far, for a pod from an operator that
// did not write annotationObservatory.
func (t *tree) startedAt(d *device, on serverRef, before string) string {
	site := ""
	if _, p, ok := t.podOf(d); ok {
		site = p.Metadata.Annotations[annotationObservatory]
	}
	return firstNonEmpty(site, before, t.siteOfServer(on))
}

// storeParks waits until the API server has the last park state of each
// mount among the handles. The mounts disconnect next, or their drivers
// stop, and an operator that starts after that can read the state only from
// the status. Another client can move a mount during the wait, so each look
// reads the mounts again. The wait has a limit, because a state that is not
// stored only keeps the dome open.
func (o *operator) storeParks(ctx context.Context, report func(string), handles []handle) {
	ctx, cancel := context.WithTimeout(ctx, settleWait)
	defer cancel()
	for _, h := range handles {
		if h.d.kind != observatory.MountKind {
			continue
		}
		err := o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
			o.readParks(t)
			last := o.parks.get(recordKey(h.d.kind, h.d.object.Metadata))
			d, ok := t.device(h.d.kind, h.d.name())
			stored := ok && d.object.Status.LastPark == last.state && d.object.Status.LastObservatory == last.observatory
			return !ok || stored, "waiting for the status of " + h.String() + " to say " + string(last.state), nil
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
				why = "is not connected, and its last report was that it is unparked: check its driver and park it, or park it by hand, delete the Mount, and remove the finalizer " + observatory.Finalizer + " from it"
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
// stopped and does not start again by itself. While a reservation holds
// the telescope, the driver can still start and the mount can park. When it
// can't, such as with a pod on a node that is lost, no other reservation
// helps, so the only way out is to do without the Mount.
func howToFreeTheDome(t *tree, site string, res *observatory.Reservation, d *device) string {
	telescope := d.object.Spec.Telescope
	switch {
	case deleting(d.object.Metadata):
		return " (its driver stopped before the mount parked: park it by hand, and then remove the finalizer " + observatory.Finalizer + " from it)"
	case observatoryOf(t.telescopes[telescope]) != site:
		return " (it was left unparked, and its telescope is not in this Observatory any more: park it by hand, and then delete the Mount and remove the finalizer " + observatory.Finalizer + " from it)"
	case res == nil:
		return " (its reservation went away before the mount parked: reserve Telescope " + telescope + " again and end the reservation, and the mount parks)"
	}
	return " (Reservation " + res.Metadata.Name + " holds Telescope " + telescope + ": if the mount's driver doesn't start, park the mount by hand, and then delete the Mount and remove the finalizer " + observatory.Finalizer + " from it)"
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

// silentMounts returns the mounts that last ran in the observatory, that no
// session runs there now, and that still count for the lock: each one that
// a person deleted and that its finalizer keeps, and each one that was left
// unparked. The mount's spec and its Telescope do not count, because an
// edit or a delete moves no mount out from under the dome. A driver without
// a session does not count either: its pod can take long to stop, such as
// on a node that was lost, and the operator no longer reads the mount.
func (o *operator) silentMounts(t *tree, site string) []*device {
	var out []*device
	for _, d := range t.devices {
		if d.kind != observatory.MountKind || !(deleting(d.object.Metadata) || o.leftUnparked(d)) {
			continue
		}
		if !o.runsAt(t, d, site) && o.parks.get(recordKey(d.kind, d.object.Metadata)).observatory == site {
			out = append(out, d)
		}
	}
	return out
}

// runsAt reports whether a reservation that holds a telescope of the
// observatory runs the mount's driver. planLocks reads such a mount from its
// driver.
func (o *operator) runsAt(t *tree, d *device, site string) bool {
	on, running := t.runningOn(d)
	if !running || on.kind != observatory.TelescopeKind || observatoryOf(t.telescopes[on.name]) != site {
		return false
	}
	_, held := o.claims.holderOf(on.name)
	return held
}

// keepsFinalizer reports whether a mount must keep its finalizer,
// because its driver stopped before it parked and a dome of the
// observatory where it last ran can close on it. Without the finalizer, a
// person who deletes the Mount would free the dome.
func (o *operator) keepsFinalizer(t *tree, d *device) bool {
	site, ok := t.observatories[o.parks.get(recordKey(d.kind, d.object.Metadata)).observatory]
	if !ok || len(domesOf(t, site)) == 0 || !slices.Contains(o.silentMounts(t, site.Metadata.Name), d) {
		return false
	}
	return o.silentMountLocks(t, o.holderOf(t, d), d)
}

// holderOf returns the reservation that holds the telescope of a mount,
// or nil.
func (o *operator) holderOf(t *tree, d *device) *observatory.Reservation {
	holder, _ := o.claims.holderOf(d.object.Spec.Telescope)
	return t.reservations[holder]
}
