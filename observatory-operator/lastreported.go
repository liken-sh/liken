package main

// A device's state conditions, such as a dome's Open, leave its status
// while nobody can read its driver. When the driver is back and the state
// is as it was, nothing changed for a trigger. But a condition that is new
// in the status has a new lastTransitionTime, and a trigger runs once for
// each of those: a mount that a person parked would unpark because the
// dome's node was silent for 20 seconds.
//
// So the write that takes a state condition out of the status puts its
// type, status, and lastTransitionTime into status.lastReported. The write
// that brings it back takes the entry out, and the condition keeps its old
// time when its status is the same. An operator that restarts in between
// finds the entry in the API server.
//
// Nothing else reads the entries. A `requires` or a trigger that took one
// for the state of the device would act on a state that nobody sees.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// nowhere reports whether a condition says that the driver answers but names
// no position, as a driver can right after its start. Nothing is known then,
// so nothing changed. Safe is different: it is Unknown whenever nobody can
// read the weather, and a trigger can close the roof for that.
func nowhere(c observatory.Condition) bool {
	return stateTypes[c.Type] && c.Type != observatory.ConditionSafe && c.Status == observatory.ConditionUnknown && c.Reason == reasonNotReported
}

// mergeReported is mergeConditions for a device. It also returns the
// entries of the next status.lastReported: the state conditions that the
// stored status has, and that next does not have or that name no position.
// They stay while a session keeps the device connected, so the next session
// starts without them.
func (o *operator) mergeReported(t *tree, d *device, stored observatory.DeviceStatus, next []observatory.Condition) (merged, transitions []observatory.Condition, last []observatory.LastReported) {
	reported := map[string]observatory.Condition{}
	for _, c := range stored.Conditions {
		if stateTypes[c.Type] && !nowhere(c) {
			reported[c.Type] = c
		}
	}
	for _, entry := range stored.LastReported {
		if _, has := reported[entry.Type]; !has {
			reported[entry.Type] = observatory.Condition{Type: entry.Type, Status: entry.Status, LastTransitionTime: entry.LastTransitionTime}
		}
	}
	kept := o.keepsConnected(t, d)
	known := slices.Clone(stored.Conditions)
	for _, c := range next {
		if !stateTypes[c.Type] || nowhere(c) {
			continue
		}
		was, has := reported[c.Type]
		if !has && kept {
			if ran := o.openedFor(t, d, c); !ran.IsZero() {
				was, has = c, true
				was.LastTransitionTime = ran
			}
		}
		if has {
			known = slices.DeleteFunc(known, func(k observatory.Condition) bool { return k.Type == c.Type })
			known = append(known, was)
		}
	}
	merged, transitions = mergeConditions(known, next)
	for _, kind := range sortedKeys(reported) {
		if c, has := conditions.Find(next, kind); kept && (!has || nowhere(c)) {
			was := reported[kind]
			last = append(last, observatory.LastReported{Type: kind, Status: was.Status, LastTransitionTime: was.LastTransitionTime})
		}
	}
	return merged, transitions, last
}

// openedFor returns the transition that a trigger which opens or unparks
// already ran for, on this status of the device's condition, in the
// current session. It returns the zero time when there is none.
//
// The status writer asks it only for a condition with no entry in
// status.lastReported. An operator from before that field can have left
// such a device behind while it was silent. Nobody can say whether its
// state changed since, and then nothing may open for it.
func (o *operator) openedFor(t *tree, d *device, c observatory.Condition) time.Time {
	var last time.Time
	for _, r := range t.withProcedures() {
		period, active := o.activePeriod(r)
		if !active {
			continue
		}
		for i, trigger := range r.procedures.Triggers {
			if trigger.When.Type != c.Type || conditionStatus(trigger.When.Status) != c.Status || !slices.ContainsFunc(trigger.Run, action.opens) {
				continue
			}
			on, err := t.resolve(r, triggerName(i)+".when", trigger.When.Kind, trigger.When.Name, false)
			if err != nil || on[0] != (target{d.kind, d.name()}) {
				continue
			}
			run, ok := o.runs.get(r.record(), triggerName(i))
			if ok && run.Since != nil && isRunFor(run, *run.Since, period) && run.Since.After(last) {
				last = *run.Since
			}
		}
	}
	return last
}
