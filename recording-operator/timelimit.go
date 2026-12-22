package main

// The end of a session that nobody ended. The operator treats it as if a
// person had disarmed the Recording, and doesn't change the spec, as
// Kubernetes does with activeDeadlineSeconds of a Job.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// deadline returns when the operator ends a session, and false when it
// never does. A session can't be repeated, so every doubt means never: a
// limit of zero, one that doesn't parse, and a session without audio.
//
// status.startedAt has the clock of the recorder's machine. A machine that
// started without the right time could report a start from years ago, and
// the limit would have passed at once. The recorder can't have started
// before the operator took the snapshot, so an earlier start is replaced
// by that time, which is the operator's own. A clock that is ahead only
// makes the session longer.
func deadline(r *recording.Recording) (time.Time, bool) {
	limit, limited := r.Spec.TimeLimit()
	if !limited || r.Status.StartedAt == nil || r.Status.Snapshot == nil {
		return time.Time{}, false
	}
	started := *r.Status.StartedAt
	if taken := r.Status.Snapshot.TakenAt; started.Before(taken) {
		started = taken
	}
	return started.Add(limit), true
}

// overLimit reports whether a session has reached its deadline. When it
// hasn't, the operator asks for a pass at that time.
func (o *operator) overLimit(r *recording.Recording) bool {
	due, limited := deadline(r)
	if !limited {
		return false
	}
	if time.Now().Before(due) {
		o.wakeAt(due)
		return false
	}
	return true
}

// readAgain replaces a Recording with what the API server has now. The watch
// can be behind, and a person can have raised the limit since. The session
// would then end although they acted in time, and it can't be repeated.
func (o *operator) readAgain(r *recording.Recording) error {
	var now recording.Recording
	if err := o.client.RequestJSON(http.MethodGet, recording.Path(r.Metadata.Namespace, r.Metadata.Name), nil, &now); err != nil {
		return fmt.Errorf("reading the Recording before its time limit ends it: %w", err)
	}
	*r = now
	return nil
}

// ended returns the Capturing condition of a session that has ended. The
// reason of a session that reached its limit stays when a person disarms
// the Recording afterward.
func ended(r *recording.Recording) conditions.Condition {
	if held, _ := conditions.Find(r.Status.Conditions, conditionCapturing); held.Reason == reasonTimeLimitReached {
		return held
	}
	if r.Armed() {
		return capturing(conditions.False, waiting{reasonTimeLimitReached, fmt.Sprintf("The session reached its maxDuration of %s and ended. To go on, create another Recording", r.Spec.MaxDuration)})
	}
	return capturing(conditions.False, waiting{reasonDisarmed, "The session has ended"})
}
