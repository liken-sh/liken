package main

import (
	"context"
	"slices"
	"strings"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// failed waits while a step of the reservation is Failed. A failed
// activation step waits only until spec.end, and then stage() starts
// deactivation to stop what activation started. A failed deactivation
// step waits with the finalizer in place, because the devices may not
// be safe to power off.
//
// A person retries with the annotation observatory.liken.sh/retry.
// failed then removes the annotation, sets each Failed step to
// Pending, records the session again from the current specs, and
// returns.
func (r *runner) failed(ctx context.Context) {
	stop := r.keepPodsWhileFailed(ctx)
	defer func() { stop() }()
	for ctx.Err() == nil {
		wake := r.o.structure.wait()
		if !r.refresh() {
			return
		}
		if _, retry := r.res.Metadata.Annotations[annotationRetry]; retry {
			stop()
			if err := r.o.send(ctx, nil, "removing the retry annotation of the Reservation "+r.name, func() error {
				r.refresh()
				return r.o.clearRetry(r.res)
			}); err != nil {
				stop = r.keepPodsWhileFailed(ctx)
				continue
			}
			for i := range r.status.Steps {
				if s := &r.status.Steps[i]; s.State == observatory.StepFailed {
					s.State, s.StartTime, s.StopTime, s.Summary = observatory.StepPending, nil, nil, ""
				}
			}
			r.status.Phase = phaseOf(r.status.Step)
			notes, err := r.recordAgain(ctx)
			if err != nil {
				return
			}
			r.save(ctx)
			r.o.record(r.res, "Retry", strings.Join(append([]string{"Retrying " + string(r.status.Step)}, notes...), "; "))
			r.awaitStore(ctx, func(res *observatory.Reservation) bool {
				_, still := res.Metadata.Annotations[annotationRetry]
				return !still
			})
			return
		}
		if r.stage() != stageFailed {
			return
		}
		r.observe(ctx)
		r.waitForChange(ctx, wake)
	}
}

// released frees the telescope for other reservations and removes the
// finalizer, so a reservation that a person deleted goes away. A
// reservation that reached spec.end stays, Released, until a person
// deletes it.
//
// The API server has Released before the telescope is free. A reservation
// that is stored as Ready is a session to run: the supervisor would start a
// new runner for it, and that runner would create the pods that the sweep
// deletes, because nobody holds the telescope.
func (r *runner) released(ctx context.Context) {
	if err := r.o.send(ctx, nil, "storing that the Reservation "+r.name+" is Released", func() error {
		if !r.refresh() || r.goesAway() {
			return nil
		}
		return r.save(ctx)
	}); err != nil {
		return
	}
	r.o.claims.release(r.res)
	r.o.structure.notify()
	_ = r.o.send(ctx, nil, "removing the finalizer of the Reservation "+r.name, func() error {
		if !r.refresh() || !hasFinalizer(r.res) {
			return nil
		}
		return r.o.setFinalizer(r.res, false)
	})
}

// goesAway reports whether the reservation is gone as soon as the operator
// removes its finalizer. Nobody reads its status after that, so a delete
// doesn't wait for the status.
func (r *runner) goesAway() bool {
	return deleting(r.res.Metadata) && slices.Equal(r.res.Metadata.Finalizers, []string{observatory.Finalizer})
}

// awaitStore waits until the operator's cached copy of the reservation
// satisfies check, or the reservation is gone. Call it after a write,
// so the next read of the cache does not return the copy from before
// the write.
func (r *runner) awaitStore(ctx context.Context, check func(*observatory.Reservation) bool) {
	_ = r.o.waitFor(ctx, nil, func(t *tree) (bool, string, error) {
		res, ok := t.reservations[r.name]
		return !ok || check(res), "", nil
	})
}
