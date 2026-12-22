package main

// A run holds its resource from its start to its end (runs.go), also while
// an action waits for its `requires` or its `after`. An unpark that waits
// for a person or for sky can wait for hours, and the rain can come
// meanwhile. The park of the same mount then waits for that run, and the
// dome's park waits for the mount. So an action that waits gives up as soon
// as a run that closes the equipment up waits for it.
//
// The run that gave up is Failed, as after a timeout. When its condition
// has a new transition, such as good weather after the rain, it runs again.
// When its condition has stayed the same through the rain, only the retry
// annotation runs it again.
//
// Only a wait gives up. An action that has begun goes on to its end, because
// nothing may stop a mount or a roof halfway.

import (
	"fmt"
	"slices"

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

// giveWay returns the error that ends the action's wait, or nil while no run
// that closes the equipment up waits for this one. waiting is what the
// action waits for, such as "waiting for Dome lab".
func (o *operator) giveWay(c procCall, a action, waiting string) error {
	if c.keepsWaiting(a) {
		return nil
	}
	other := o.runs.closingBehind(c.res.record())
	if other == "" {
		return nil
	}
	return fmt.Errorf("stopped %s, because the run of %s can park or close the equipment and waited for this one", waiting, other)
}
