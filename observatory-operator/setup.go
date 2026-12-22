package main

// A person confirms that a resource is set up by writing the SetUp
// condition through the status subresource, the way an outside
// controller writes a pod's readiness gate. The status writer replaces
// the whole status on each write, so it copies SetUp from the stored
// status.
//
// SetUp expires on its own, so nobody has to withdraw it in the
// morning: at status.setUpUntil when the person wrote one, and
// otherwise at the first dawn after its lastTransitionTime at the
// resource's Observatory (dawn.go). The operator then sets it to False
// with the reason Expired. No watch event arrives at that moment, so
// the status writer sets a timer for the next expiry.
//
// The operator doesn't know a dawn that sky has not answered yet. The
// SetUp then stays True, and a reservation that requires it waits
// (requires.go), because it may have expired hours ago.

import (
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// withStoredSetUp appends the stored SetUp to the composed conditions, unless
// they already have one.
func withStoredSetUp(stored, composed []observatory.Condition) []observatory.Condition {
	if c, ok := conditions.Find(stored, observatory.ConditionSetUp); ok {
		if _, has := conditions.Find(composed, observatory.ConditionSetUp); !has {
			composed = append(composed, c)
		}
	}
	return composed
}

// home is where a resource is set up: its Observatory, and what the
// operator knows about the nights there.
type home struct {
	site   *observatory.Observatory
	nights *nights
}

// setUpExpiry returns when a SetUp that is True expires: at until when
// it is set, else at the first dawn after its lastTransitionTime at
// its home. It returns the zero time when SetUp is not True, or when at
// is nil because the resource has no Observatory, such as a device that
// is not installed in a telescope. When such a device is installed
// later, its expiry is still the first dawn after lastTransitionTime.
//
// known is false when SetUp expires at a dawn that the operator doesn't
// know. The setUpExpiryTime in the resource's status can't fill in for it
// after a restart. It can be the setUpUntil of an earlier SetUp, or a dawn
// from before the Observatory moved, and nothing in the status tells these
// apart. The night in the Observatory's status can (storedNight).
func setUpExpiry(c observatory.Condition, until *time.Time, at *home) (expiry time.Time, known bool) {
	switch {
	case c.Status != observatory.ConditionTrue:
		return time.Time{}, true
	case until != nil:
		return *until, true
	case at == nil:
		return time.Time{}, true
	}
	return at.nights.dawnAfter(c.LastTransitionTime, at.site)
}

// expireSetUp sets a SetUp that is past its expiry to False with the
// reason Expired. It returns the new condition, or nil when nothing
// changed, so the caller posts the Event only after its status write
// succeeds.
func expireSetUp(list *[]observatory.Condition, until *time.Time, at *home) *observatory.Condition {
	c, ok := conditions.Find(*list, observatory.ConditionSetUp)
	if !ok {
		return nil
	}
	expiry, _ := setUpExpiry(c, until, at)
	if expiry.IsZero() || time.Now().Before(expiry) {
		return nil
	}
	next := condition(observatory.ConditionSetUp, observatory.ConditionFalse, observatory.ReasonExpired,
		fmt.Sprintf("Expired at %s: %s", expiry.UTC().Format(time.RFC3339), lowerFirst(firstNonEmpty(c.Message, "set up"))))
	next.ObservedGeneration = c.ObservedGeneration
	if !conditions.Set(list, next) {
		return nil
	}
	expired, _ := conditions.Find(*list, observatory.ConditionSetUp)
	return &expired
}

// expiryTime returns the value of status.setUpExpiryTime, or nil when
// SetUp does not expire or the operator doesn't know when. A person who
// lets SetUp last until dawn leaves setUpUntil unset, and this field is
// then the only place that `kubectl get` shows when SetUp ends.
func expiryTime(list []observatory.Condition, until *time.Time, at *home) *time.Time {
	c, ok := conditions.Find(list, observatory.ConditionSetUp)
	if !ok {
		return nil
	}
	expiry, _ := setUpExpiry(c, until, at)
	if expiry.IsZero() {
		return nil
	}
	expiry = expiry.UTC()
	return &expiry
}

// nextExpiry returns the earlier of earliest and the stored SetUp's
// expiry, when that expiry is in the future, for the status writer's
// timer. A zero earliest means no expiry yet.
func nextExpiry(earliest time.Time, list []observatory.Condition, until *time.Time, at *home) time.Time {
	c, ok := conditions.Find(list, observatory.ConditionSetUp)
	if !ok {
		return earliest
	}
	expiry, _ := setUpExpiry(c, until, at)
	return earlier(earliest, expiry)
}

// earlier returns the earlier of earliest and a time that is in the
// future. A zero earliest means no time yet.
func earlier(earliest, next time.Time) time.Time {
	if !next.After(time.Now()) || (!earliest.IsZero() && earliest.Before(next)) {
		return earliest
	}
	return next
}

func (o *operator) homeOf(t *tree, kind observatory.Kind, name string) *home {
	if site, ok := t.observatories[t.observatoryOf(kind, name)]; ok {
		return &home{site, o.nights}
	}
	return nil
}

// setUpUntil returns the setUpUntil in a resource's status.
func (t *tree) setUpUntil(kind observatory.Kind, name string) *time.Time {
	switch kind {
	case observatory.TelescopeKind:
		if telescope, ok := t.telescopes[name]; ok {
			return telescope.Status.SetUpUntil
		}
	case observatory.ObservatoryKind:
		if site, ok := t.observatories[name]; ok {
			return site.Status.SetUpUntil
		}
	default:
		if d, ok := t.device(kind, name); ok {
			return d.object.Status.SetUpUntil
		}
	}
	return nil
}

// setUpEnded returns whether a SetUp that is still True counts as False
// for something that would start: its expiry has passed, or the operator
// doesn't know its expiry, which can then have passed too. A telescope
// that was set up last night can be covered or put away now. why follows
// the name of the condition in a message, and is "" when the condition's
// own status says enough. known is false when the operator doesn't know the
// expiry.
//
// Ask it only for something that starts or opens (needsTonight). A close
// or a park that waited here would leave the equipment in the rain.
func (o *operator) setUpEnded(t *tree, g target, c observatory.Condition) (ended, known bool, why string) {
	if c.Type != observatory.ConditionSetUp || c.Status != observatory.ConditionTrue {
		return false, true, ""
	}
	at := o.homeOf(t, g.kind, g.name)
	expiry, known := setUpExpiry(c, t.setUpUntil(g.kind, g.name), at)
	if known {
		return !expiry.IsZero() && !time.Now().Before(expiry), true, ""
	}
	if reason := o.nights.refusalOf(endAfter(c.LastTransitionTime, at.site)); reason != "" {
		return true, false, ", which is True, but sky refused to say when it expires: " + reason
	}
	if o.nights.trouble() != "" {
		return true, false, ", which is True, but sky doesn't answer when it expires"
	}
	return true, false, ""
}

// needsTonight returns whether an action of the run that requires a SetUp
// needs one of this night. A trigger can open a dome again after rain, so
// an opening needs it in every procedure. A close or a park never does.
//
// A job can open or close a roof that has no driver, and the operator can't
// tell which. A deactivation's job never waits, and a trigger's job waits
// only when its condition is no reason to close. The other actions of the
// run can't decide it: another resource's park can wait for this run
// through its `after`, and a run that opens a roof can park a mount first.
func (c procCall) needsTonight(a action) bool {
	switch a.State {
	case string(observatory.StateUnparked), string(observatory.StateOpen):
		return true
	case string(observatory.StateParked), string(observatory.StateClosed):
		return false
	}
	return c.trigger == observatory.TriggerActivation || (a.Job != nil && c.when.Type != "" && !reasonToClose(c.when))
}

// reasonToClose returns whether a trigger's condition can be why the
// equipment closes up. A status of False or Unknown always can, such as a
// Safe that is no longer True. A True can when it reports a problem, as
// MoveStopped and AttentionNeeded do, and when it is Parked, because a
// roof that moves over a telescope closes once the mount is parked.
//
// Add a new condition here when its True is a reason to close, unless
// badStatus already has it.
func reasonToClose(when observatory.When) bool {
	return conditionStatus(when.Status) != observatory.ConditionTrue ||
		when.Type == observatory.ConditionParked ||
		badStatus(observatory.Condition{Type: when.Type}) == observatory.ConditionTrue
}
