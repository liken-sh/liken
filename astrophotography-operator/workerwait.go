package main

// Each frame needs the reservation's worker, which reports the free space
// of the outbox and finds the stars of a centering frame. A target whose
// centering fails is not tried again in that reservation. So the runner
// asks the worker for its report before it slews to a target, and waits
// for as long as the worker doesn't answer.
//
// It waits whether or not the target will be centered. A Solver that is
// not Ready now can be Ready after the slew, for example when an upgrade
// replaces both pods, and the runner would then center without a worker.

import (
	"context"
	"fmt"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
)

// waitForWorker returns when the worker answers. It returns true when the work on the target is over, such
// as when a person suspended it during the wait.
func (w *work) waitForWorker(ctx context.Context) (bool, error) {
	reported, reason := false, ""
	for {
		wake := w.r.o.changed.wait()
		_, away := w.r.o.outboxOf(ctx, w.r.namespace, w.r.name)
		if away == nil || ctx.Err() != nil {
			return false, ctx.Err()
		}
		// The write of the condition is itself a change that wakes this
		// loop, and the text of away can differ from try to try. So the
		// condition is written again only when the pod's reason changed.
		if now := w.r.o.workerFault(w.r.namespace, w.r.name); !reported || now != reason {
			reported, reason = true, now
			if err := w.reportWorkerAway(reason, away); err != nil {
				return true, err
			}
		}
		// A change of the pod wakes the runner. A worker can also start to
		// answer with no change that the operator watches, such as when a
		// NetworkPolicy is corrected, and retryWait is for that.
		if !sleep(ctx, retryWait, wake) {
			return true, ctx.Err()
		}
		if _, over, err := w.reread(ctx); over || err != nil {
			return true, err
		}
	}
}

func (w *work) reportWorkerAway(reason string, away error) error {
	message := fmt.Sprintf("Reservation %s waits with the slew to %s, because its worker, which looks after the outbox, doesn't answer: ", w.r.name, w.target.Spec.Object)
	if reason != "" {
		message += "its pod cannot start: " + reason
	} else {
		message += away.Error()
	}
	w.r.logf("target %s: %s", targetName(w.target), message)
	return w.setImaging(false, astrophotography.ReasonWorkerNotReady, message)
}

// workerFault returns why the pod of a reservation's worker can't start,
// or "" when there is no pod or the pod has no such reason.
func (o *operator) workerFault(namespace, reservation string) string {
	p := reportedPod(o.podsOf(namespace, workerLabel, reservation))
	if p == nil {
		return ""
	}
	return p.cannotStart()
}
