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

// longestNight is over the longest time from a SetUp to the end of its
// night. It is 24 hours and some minutes on most days. On the first day
// of a midnight sun, the end moves from a sunrise near midnight to the
// next noon.
const longestNight = 36 * time.Hour

// setUpExpiry returns when a SetUp that is True expires: at until when
// it is set, else at the first dawn after its lastTransitionTime at
// its home. It returns the zero time when SetUp is not True, or when at
// is nil because the resource has no Observatory, such as a device that
// is not installed in a telescope. When such a device is installed
// later, its expiry is still the first dawn after lastTransitionTime.
//
// known is false when SetUp expires at a dawn that the operator doesn't
// know. stored is the setUpExpiryTime in the resource's status, the dawn
// that an operator found before a restart. It counts only while the
// operator doesn't know better, and only when it can be the dawn of this
// SetUp. It can also be the setUpUntil of an earlier one.
func setUpExpiry(c observatory.Condition, until, stored *time.Time, at *home) (expiry time.Time, known bool) {
	switch {
	case c.Status != observatory.ConditionTrue:
		return time.Time{}, true
	case until != nil:
		return *until, true
	case at == nil:
		return time.Time{}, true
	}
	if dawn, ok := at.nights.dawnAfter(c.LastTransitionTime, at.site); ok {
		return dawn, true
	}
	if stored != nil && stored.After(c.LastTransitionTime) && stored.Sub(c.LastTransitionTime) < longestNight {
		return *stored, true
	}
	return time.Time{}, false
}

// expireSetUp sets a SetUp that is past its expiry to False with the
// reason Expired. It returns the new condition, or nil when nothing
// changed, so the caller posts the Event only after its status write
// succeeds.
func expireSetUp(list *[]observatory.Condition, until, stored *time.Time, at *home) *observatory.Condition {
	c, ok := conditions.Find(*list, observatory.ConditionSetUp)
	if !ok {
		return nil
	}
	expiry, _ := setUpExpiry(c, until, stored, at)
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
func expiryTime(list []observatory.Condition, until, stored *time.Time, at *home) *time.Time {
	c, ok := conditions.Find(list, observatory.ConditionSetUp)
	if !ok {
		return nil
	}
	expiry, _ := setUpExpiry(c, until, stored, at)
	if expiry.IsZero() {
		return nil
	}
	expiry = expiry.UTC()
	return &expiry
}

// nextExpiry returns the earlier of earliest and the stored SetUp's
// expiry, when that expiry is in the future, for the status writer's
// timer. A zero earliest means no expiry yet.
func nextExpiry(earliest time.Time, list []observatory.Condition, until, stored *time.Time, at *home) time.Time {
	c, ok := conditions.Find(list, observatory.ConditionSetUp)
	if !ok {
		return earliest
	}
	expiry, _ := setUpExpiry(c, until, stored, at)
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

// setUpOf returns the setUpUntil and the setUpExpiryTime in a resource's
// status.
func (t *tree) setUpOf(kind observatory.Kind, name string) (until, expiry *time.Time) {
	switch kind {
	case observatory.TelescopeKind:
		if telescope, ok := t.telescopes[name]; ok {
			return telescope.Status.SetUpUntil, telescope.Status.SetUpExpiryTime
		}
	case observatory.ObservatoryKind:
		if site, ok := t.observatories[name]; ok {
			return site.Status.SetUpUntil, site.Status.SetUpExpiryTime
		}
	default:
		if d, ok := t.device(kind, name); ok {
			return d.object.Status.SetUpUntil, d.object.Status.SetUpExpiryTime
		}
	}
	return nil, nil
}

// setUpEnded returns whether a SetUp that is still True counts as False
// for something that would start: its expiry has passed, or the operator
// doesn't know its expiry, which can then have passed too. A telescope
// that was set up last night can be covered or put away now. why follows
// the name of the condition in a message, and is "" when the condition's
// own status says enough.
//
// Ask it only for something that starts or opens (needsTonight). A close
// or a park that waited here would leave the equipment in the rain.
func (o *operator) setUpEnded(t *tree, g target, c observatory.Condition) (ended bool, why string) {
	if c.Type != observatory.ConditionSetUp || c.Status != observatory.ConditionTrue {
		return false, ""
	}
	until, stored := t.setUpOf(g.kind, g.name)
	expiry, known := setUpExpiry(c, until, stored, o.homeOf(t, g.kind, g.name))
	if !known && o.nights.trouble() != "" {
		return true, ", which is True, but sky doesn't answer when it expires"
	}
	return !known || (!expiry.IsZero() && !time.Now().Before(expiry)), ""
}

// needsTonight returns whether an action that requires a SetUp needs one
// of this night. A trigger can open a dome again after rain, so an opening
// needs it in every procedure. A close or a park never does. For the other
// actions of a trigger, such as a job, the operator can't tell whether they
// open or close something, so they take the condition as it is.
func (a action) needsTonight(trigger string) bool {
	switch a.State {
	case string(observatory.StateUnparked), string(observatory.StateOpen):
		return true
	case string(observatory.StateParked), string(observatory.StateClosed):
		return false
	}
	return trigger == observatory.TriggerActivation
}
