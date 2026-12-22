package main

// The Deactivation step attempts everything. It is the last chance of
// the night to leave the equipment safe, so a dust cap that sticks must
// not keep the mount from its park. Each resource's own list still stops
// at its first failure, because the list is the owner's order.
//
// The tiers keep their order: the devices of the trains, then the
// mount, then the dome. A tier starts when the one before it has ended,
// well or not. Only a camera's warm holds up no tier. It takes up to its
// whole timeout on a cold night, and rain must not wait for it.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// closingRuns is the runs of one Deactivation step.
type closingRuns struct {
	r    *runner
	w    *stepWork
	plan *stepPlan

	group sync.WaitGroup
	mu    sync.Mutex
	// ended has the resources whose run ended, by key, and failures has
	// the errors in the order in which the runs failed.
	ended    map[string]bool
	failures []error
}

// runTiers runs plan.tiers[from:to] in order, and returns when only
// warm actions keep the last tier's runs from their end. A failure
// stops nothing, because the drivers' park locks judge whether a dome
// can close over a mount that failed to park.
//
// It never starts a run again that failed during this step, such as
// after an operator restart: a park that stopped short may have been
// stopped by a person. Only a retry of the step starts it again, which
// gives the step a new start time.
func (c *closingRuns) runTiers(ctx context.Context, from, to int) {
	ev := c.plan.event()
	start := *c.r.step(c.w.name).StartTime
	for _, members := range c.plan.tiers[from:to] {
		for _, m := range members {
			c.group.Go(func() {
				err := c.r.o.runProcedure(ctx, procCall{
					res: m.res, trigger: c.plan.trigger, actions: m.res.actionsOf(c.plan.trigger),
					since: m.since, rerunBefore: start, ending: true, on: m.on, event: ev,
				})
				c.mu.Lock()
				defer c.mu.Unlock()
				c.ended[m.res.key()] = true
				if err != nil {
					c.failures = append(c.failures, err)
				}
				c.r.o.changed.notify()
			})
		}
		c.follow(members, c.warmsOrEnded)
	}
}

// follow copies the runs' progress into the step's record until until
// is true for each member.
func (c *closingRuns) follow(members []stepRun, until func(stepRun) bool) {
	for {
		wake := c.r.o.changed.wait()
		all := true
		for _, m := range members {
			all = all && until(m)
		}
		// The copy comes after the check. A run can write its last action
		// between the two, and follow returns without another copy.
		c.r.copyActions(c.w, c.plan)
		if all {
			return
		}
		<-wake
	}
}

// all returns every run of the step.
func (c *closingRuns) all() []stepRun {
	var out []stepRun
	for _, tier := range c.plan.tiers {
		out = append(out, tier...)
	}
	return out
}

func (c *closingRuns) hasEnded(m stepRun) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended[m.res.key()]
}

// warmsOrEnded reports whether the run ended or is at a warm action.
func (c *closingRuns) warmsOrEnded(m stepRun) bool {
	if c.hasEnded(m) {
		return true
	}
	for _, a := range c.actions(m) {
		if a.run.State == observatory.StepRunning {
			return a.Warm != nil
		}
	}
	return false
}

// movesEnded reports whether each action of the run except warm ended.
func (c *closingRuns) movesEnded(m stepRun) bool {
	if c.hasEnded(m) {
		return true
	}
	recorded := c.actions(m)
	for _, a := range recorded {
		if a.Warm == nil && !ended(a.run.State) {
			return false
		}
	}
	return len(recorded) > 0
}

type closingAction struct {
	action
	run observatory.ActionRun
}

// actions returns the actions of a member with their records, or
// nothing before the run has a record.
func (c *closingRuns) actions(m stepRun) []closingAction {
	run, ok := c.r.o.runs.get(m.res.record(), c.plan.trigger)
	actions := m.res.actionsOf(c.plan.trigger)
	if !ok || !isRunFor(run, m.since, time.Time{}) || !sameActions(run, actions) {
		return nil
	}
	var out []closingAction
	for i, a := range actions {
		out = append(out, closingAction{action: a, run: run.Actions[i]})
	}
	return out
}

// finish waits for every run, the warm actions included, and returns the
// failures. Disconnect comes next, and a camera whose driver
// disconnects during a warm can't switch its cooler off.
func (c *closingRuns) finish() error {
	c.follow(c.all(), c.hasEnded)
	c.group.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.failures) == 0 {
		return nil
	}
	var texts []string
	for _, err := range c.failures {
		texts = append(texts, err.Error())
	}
	return errors.New(strings.Join(texts, "; "))
}
