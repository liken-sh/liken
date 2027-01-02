package main

// Each frame needs the reservation's outbox pod, which reports the free space
// of the outbox and finds the stars of a centering frame. A target whose
// centering fails is not tried again in that reservation. So the runner
// asks the outbox pod for its report before it slews to a target, and waits
// for as long as the outbox pod doesn't answer.
//
// It waits whether or not the target will be centered. A Solver that is
// not Ready now can be Ready after the slew, for example when an upgrade
// replaces both pods, and the runner would then center without an outbox pod.

import (
	"context"
	"fmt"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
)

// waitForOutbox returns when the outbox pod answers. It returns true when the
// work on the target is over, such as when a person suspended it during
// the wait.
func (w *work) waitForOutbox(ctx context.Context) (bool, error) {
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
		if now := w.r.o.outboxFault(w.r.namespace, w.r.name); !reported || now != reason {
			reported, reason = true, now
			if err := w.reportOutboxAway(reason, away); err != nil {
				return true, err
			}
		}
		// A change of the pod wakes the runner. An outbox pod can also start to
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

func (w *work) reportOutboxAway(reason string, away error) error {
	message := fmt.Sprintf("Reservation %s waits with the slew to %s, because its outbox pod, which looks after the outbox, doesn't answer: ", w.r.name, w.target.Spec.Object)
	if reason != "" {
		message += "its pod cannot start: " + reason
	} else {
		message += away.Error()
	}
	w.r.logf("target %s: %s", targetName(w.target), message)
	return w.setImaging(false, astrophotography.ReasonOutboxNotReady, message)
}

// outboxFault returns why a reservation's outbox pod can't start, or "" when
// nothing says so. Without an image the operator creates no pod, so then the
// reason is the operator's own.
func (o *operator) outboxFault(namespace, reservation string) string {
	p := reportedPod(o.podsOf(namespace, outboxLabel, reservation))
	if p != nil {
		return p.cannotStart()
	}
	if o.imagesFault != nil {
		return o.imagesFault.Error()
	}
	return ""
}
