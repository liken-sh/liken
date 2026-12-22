package main

// The park locks (locks.go) keep the dome open while a mount reports
// that it is unparked. A mount whose driver reports no park state can be
// in any position, so it also keeps the dome open, until one of these
// says that the dome can close:
//
//   - The session never connected the mount, so the session never moved
//     it. A telescope that waits in Requires, or whose mount's pod never
//     started, is such a case.
//   - The mount's own deactivation parked it: the action `state: Parked`
//     is Done. The end of the reservation's Deactivation step says less,
//     because a step can end while the mount's park was Skipped.
//   - The mount's deactivation ended and has no `state: Parked`. Its
//     owner leaves it where it is on purpose.
//
// A mount that a person deletes during the session runs its deactivation
// and loses its driver (leaves.go). When its park did not end Done, the
// operator keeps the mount's finalizer, so the object stays in the lock
// also after its reservation is gone. A person who has parked the mount
// removes the finalizer.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// parkAction and unparkAction are how a run records the actions that park
// and unpark a mount or a dome.
var (
	parkAction   = action{State: string(observatory.StateParked)}.String()
	unparkAction = action{State: string(observatory.StateUnparked)}.String()
)

// silentMountLocks reports whether a mount that reports no park state
// keeps the domes of its observatory open. res is the reservation that
// holds the mount's telescope, or nil when no reservation does.
func (o *operator) silentMountLocks(t *tree, res *observatory.Reservation, d *device) bool {
	park, asked := o.sessionPark(res, d)
	switch {
	case res == nil:
		// The session's record went away with the reservation, so only
		// the mount's own runs are left. Its deactivation skips the park
		// only of a mount that the session never connected.
		return (asked && !ended(park)) || o.stranded(d)
	case !d.touched(t):
		return false
	case asked:
		return park != observatory.StepDone
	}
	return !deactivationEnded(res) || asksToPark(d)
}

// stranded reports whether the last session of a mount unparked it and
// went away before the mount's deactivation, which happens only when a
// person removes the finalizer of a reservation. The mount's driver
// stops then, and the mount stays where it was. The next session that
// parks the mount ends it.
func (o *operator) stranded(d *device) bool {
	if !asksToPark(d) {
		return false
	}
	var unparked, parked time.Time
	for _, run := range o.runs.of(recordKey(d.kind, d.object.Metadata)) {
		for _, a := range run.Actions {
			switch {
			case a.StartTime == nil:
			case a.Action == unparkAction && a.State != observatory.StepSkipped && a.StartTime.After(unparked):
				unparked = *a.StartTime
			case a.Action == parkAction && ended(a.State) && a.StartTime.After(parked):
				parked = *a.StartTime
			}
		}
	}
	return unparked.After(parked)
}

// howToFreeTheDome says what ends the lock of a mount that no reservation
// holds. Its driver has stopped, so only a person can say that the dome
// clears it. The dome stays open until then.
func howToFreeTheDome(telescope string, d *device) string {
	if deleting(d.object.Metadata) {
		return " (its driver stopped before the mount parked: park it by hand, and then remove the finalizer " + observatory.Finalizer + " from it)"
	}
	return " (its reservation went away before the mount parked: reserve Telescope " + telescope + " again and end the reservation, and the mount parks)"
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
//
// The reservation's Deactivation step has a copy of the action, and the
// step's end is written before the mount's own status. An operator that
// stops between the two writes finds only the copy.
func (o *operator) sessionPark(res *observatory.Reservation, d *device) (observatory.StepState, bool) {
	if res != nil {
		if s := findStep(res.Status.Steps, observatory.StepDeactivation); s != nil {
			for _, a := range s.Actions {
				if a.Kind == d.kind.Name && a.Name == d.name() && a.Action == parkAction && a.State == observatory.StepDone {
					return a.State, true
				}
			}
		}
	}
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
	return slices.ContainsFunc(d.object.Spec.Deactivation, func(a action) bool { return a.String() == parkAction })
}

// deletedMounts returns the mounts of a telescope that a person deleted
// and whose driver no longer runs. Only their finalizer keeps them.
func (t *tree) deletedMounts(telescope string) []*device {
	var out []*device
	for _, d := range t.devices {
		if d.kind != observatory.MountKind || !deleting(d.object.Metadata) || d.object.Spec.Telescope != telescope {
			continue
		}
		if _, running := t.runningOn(d); !running {
			out = append(out, d)
		}
	}
	return out
}

// leftUnparked reports whether a deleted mount must keep its finalizer,
// because its driver stopped before it parked and a dome of its
// observatory can close on it.
func (o *operator) leftUnparked(t *tree, d *device) bool {
	telescope, ok := t.telescopes[d.object.Spec.Telescope]
	if !ok || !slices.Contains(t.deletedMounts(telescope.Metadata.Name), d) {
		return false
	}
	site, ok := t.observatories[telescope.Spec.Observatory]
	if !ok || len(domesOf(t, site)) == 0 {
		return false
	}
	holder, _ := o.claims.holderOf(telescope.Metadata.Name)
	return o.silentMountLocks(t, t.reservations[holder], d)
}
