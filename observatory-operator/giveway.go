package main

// A run holds its resource from its start to its end (runs.go), also while
// an action waits. An unpark that waits for a person or for sky can wait
// for hours, and the rain can come meanwhile. The park of the same mount
// then waits for that run, and the dome's park waits for the mount. So a
// run gives its resource up to a run that closes the equipment up:
//
//   - A closing trigger (closingtriggers.go) ends every other run of its
//     device, whatever the run does. A move that has started still goes to
//     its end, because nothing may stop a mount or a roof halfway.
//   - Any other run that closesUp ends only a wait: for a `requires`, for
//     an `after`, or for a closing trigger to end. An action that has begun
//     goes on, because the run can be a job that does not need the device.
//
// An activation that gave way runs again after the other run. Every other
// run is Failed, as after a timeout. When its condition has a new
// transition, such as good weather after the rain, it runs again. When its
// condition has stayed the same through the rain, only the retry
// annotation runs it again.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// closesUp reports whether the equipment can close up only after this run:
// the run parks or closes something, or its condition is a reason to close.
// The second also covers a run that parks nothing itself, such as a
// telescope's job in the rain, because the park of another resource can wait
// for it through its `after`.
func (c procCall) closesUp() bool {
	return c.forClosing() || slices.ContainsFunc(c.actions, action.closes)
}

// forClosing reports whether the run's own event is a reason to close: the
// end of a session, or a trigger's condition such as Safe=False.
func (c procCall) forClosing() bool {
	return c.trigger == observatory.TriggerDeactivation || (c.when.Type != "" && reasonToClose(c.when))
}

func (a action) closes() bool {
	return a.State == string(observatory.StateParked) || a.State == string(observatory.StateClosed)
}

func (a action) opens() bool {
	return a.State == string(observatory.StateUnparked) || a.State == string(observatory.StateOpen)
}

// keepsWaiting reports whether the action is itself part of closing up. A
// dome's park waits for the mounts through its `after`, and another run that
// closes the dome is no reason to end that wait: the dome would then close
// before the mounts are parked, or not at all.
func (c procCall) keepsWaiting(a action) bool {
	return a.leavesSafe() || (c.forClosing() && !a.opens())
}

// waits runs wait, a wait of the run's action. givesUp says that the run
// gives the wait up for any run that closesUp.
func (c procCall) waits(givesUp bool, wait func() error) error {
	c.waiting.Store(givesUp)
	defer c.waiting.Store(false)
	return wait()
}

// claimOf returns the run's claim on its resource. end cancels the run's
// turn.
func claimOf(c procCall, end func(error)) claim {
	mine := claim{label: c.label(), closing: c.closing, closesUp: c.closesUp()}
	if !c.closing && c.trigger != observatory.TriggerDeactivation {
		mine.yield = func(to claim) {
			if to.closing || c.waiting.Load() {
				end(gaveWay{to.label})
			}
		}
	}
	return mine
}

func newWaiting() *atomic.Bool { return &atomic.Bool{} }

// gaveWay cancels the turn of a run whose resource another run needs.
type gaveWay struct{ to string }

func (g gaveWay) Error() string {
	return "the run of " + g.to + " can park or close the equipment and waited for this one"
}

// goesOn reports whether the cause ends only this turn of the run, which is
// so for an activation that gave way.
func (c procCall) goesOn(cause error) bool {
	return errors.As(cause, new(gaveWay)) && c.trigger == observatory.TriggerActivation
}

// gaveUp returns the failure of a run that gave way for good, or nil when
// the cause is another one. doing is what its action reported last.
func (c procCall) gaveUp(cause error, doing string) error {
	if !errors.As(cause, new(gaveWay)) || c.goesOn(cause) {
		return nil
	}
	switch {
	case doing == "":
		doing = "not begun"
	case strings.HasPrefix(doing, "waiting "):
		doing = "stopped " + doing
	default:
		doing = "gave way while " + doing
	}
	return fmt.Errorf("%s, because %w", doing, cause)
}
