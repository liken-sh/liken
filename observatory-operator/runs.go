package main

// The operator keeps the runs of each resource's procedures in memory,
// and the status writer copies them to the resource's
// status.procedures. A restarted operator loads them back from the
// stored statuses before any runner or trigger starts, and resumes each
// run that is Running.
//
// Runs are keyed by the object's UID as well as its name, so a Dome that
// a person deletes and creates again with the same name starts with no
// runs, and its activation runs again.

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

type runRecords struct {
	mu sync.Mutex
	// runs holds the last run of each trigger, by recordKey and then
	// by trigger.
	runs map[string]map[string]observatory.ProcedureRun
	// busy holds the trigger of the run in progress, by recordKey.
	busy map[string]string
	// closing holds the runs that close the equipment up and that wait in
	// acquire, by recordKey. The run in progress gives up a wait of its own
	// for them (giveWay).
	closing map[string][]string
	// changed is notified when a run changes, waits, or ends, which wakes
	// the status writer, every caller waiting in acquire, and every action
	// waiting in waitFor.
	changed *changeNotifier
}

func newRunRecords(changed *changeNotifier) *runRecords {
	return &runRecords{runs: map[string]map[string]observatory.ProcedureRun{}, busy: map[string]string{}, closing: map[string][]string{}, changed: changed}
}

func recordKey(kind observatory.Kind, meta observatory.ObjectMeta) string {
	return kind.Name + "/" + meta.Name + "/" + meta.UID
}

func (r resource) record() string { return recordKey(r.kind, r.meta) }

// load loads the runs from the status.procedures of each resource.
func (r *runRecords) load(t *tree) {
	r.mu.Lock()
	defer r.mu.Unlock()
	load := func(key string, runs []observatory.ProcedureRun) {
		for _, run := range runs {
			if r.runs[key] == nil {
				r.runs[key] = map[string]observatory.ProcedureRun{}
			}
			r.runs[key][run.Trigger] = run
		}
	}
	for _, d := range t.devices {
		load(recordKey(d.kind, d.object.Metadata), d.object.Status.Procedures)
	}
	for _, telescope := range t.telescopes {
		load(recordKey(observatory.TelescopeKind, telescope.Metadata), telescope.Status.Procedures)
	}
	for _, site := range t.observatories {
		load(recordKey(observatory.ObservatoryKind, site.Metadata), site.Status.Procedures)
	}
}

// forget deletes the runs of each object that is no longer in the
// stores. It takes the snapshot while it holds the lock, so a put from a
// runner that saw a newer tree waits until forget returns and is not
// deleted. A put for a deleted object after forget returns is deleted by
// the next call.
func (r *runRecords) forget(snapshot func() *tree) {
	r.mu.Lock()
	defer r.mu.Unlock()
	live := map[string]bool{}
	for _, res := range snapshot().withProcedures() {
		live[res.record()] = true
	}
	for key := range r.runs {
		if !live[key] {
			delete(r.runs, key)
		}
	}
}

func (r *runRecords) get(key, trigger string) (observatory.ProcedureRun, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[key][trigger]
	run.Actions = slices.Clone(run.Actions)
	return run, ok
}

func (r *runRecords) put(key string, run observatory.ProcedureRun) {
	r.mu.Lock()
	if r.runs[key] == nil {
		r.runs[key] = map[string]observatory.ProcedureRun{}
	}
	run.Actions = slices.Clone(run.Actions)
	r.runs[key][run.Trigger] = run
	r.mu.Unlock()
	r.changed.notify()
}

// list returns the runs of one resource in trigger order: activation,
// deactivation, and then each item of spec.triggers.
func (r *runRecords) list(key string) []observatory.ProcedureRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []observatory.ProcedureRun
	for _, run := range r.runs[key] {
		out = append(out, run)
	}
	slices.SortFunc(out, func(a, b observatory.ProcedureRun) int { return triggerOrder(a.Trigger) - triggerOrder(b.Trigger) })
	return out
}

func triggerOrder(trigger string) int {
	switch trigger {
	case observatory.TriggerActivation:
		return 0
	case observatory.TriggerDeactivation:
		return 1
	}
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(trigger, "triggers["), "]"))
	return 2 + n
}

// acquire marks the resource busy with this trigger's run, after
// waiting for any other run of the resource to release it, because two
// runs at once would send the device conflicting targets, such as a park
// and an unpark. Each time it starts to wait behind a different trigger,
// it calls waiting with that trigger. closes says that the run closes the
// equipment up, and tells the run in progress so while this one waits.
func (r *runRecords) acquire(ctx context.Context, key, trigger string, closes bool, waiting func(holder string)) error {
	reported := ""
	if closes {
		r.mu.Lock()
		r.closing[key] = append(r.closing[key], trigger)
		r.mu.Unlock()
		r.changed.notify()
		defer r.stopClosing(key, trigger)
	}
	for {
		wake := r.changed.wait()
		r.mu.Lock()
		holder, held := r.busy[key]
		if !held {
			r.busy[key] = trigger
			r.mu.Unlock()
			return nil
		}
		r.mu.Unlock()
		if holder != reported {
			reported = holder
			waiting(holder)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-wake:
		}
	}
}

func (r *runRecords) stopClosing(key, trigger string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.Index(r.closing[key], trigger); i >= 0 {
		r.closing[key] = slices.Delete(r.closing[key], i, i+1)
	}
	if len(r.closing[key]) == 0 {
		delete(r.closing, key)
	}
}

// closingBehind returns the trigger of a run that closes the equipment up
// and waits for the resource's run in progress, or "".
func (r *runRecords) closingBehind(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if waiting := r.closing[key]; len(waiting) > 0 {
		return waiting[0]
	}
	return ""
}

func (r *runRecords) release(key string) {
	r.mu.Lock()
	delete(r.busy, key)
	r.mu.Unlock()
	r.changed.notify()
}

// of returns the runs of one resource, one for each trigger.
func (r *runRecords) of(key string) []observatory.ProcedureRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Values(r.runs[key]))
}
