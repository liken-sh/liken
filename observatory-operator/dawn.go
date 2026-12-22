package main

// Dawn at an Observatory's spec.location: the end of a night. A SetUp
// with no --until expires at dawn, and a reservation that is still
// waiting for its requirements at dawn gives up.
//
// On most nights, dawn is astronomical dawn, when the sun rises through
// 18 degrees below the horizon. After that the sky is too bright to
// image faint targets.
//
// The operator asks sky, a container of its own pod, when the sun rises
// (celestial/sky). sky can be down, slow, or restarting at any moment,
// and an operator that waited for it could be late to close a roof. So
// only the goroutine of nights.run talks to sky, and every other one
// reads what is already known and never waits. A night whose end isn't
// known is a question for that goroutine, which wakes the operator when
// it has the answer.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// skySocket is where sky listens. deploy/operator.yaml mounts its
// directory into both containers.
const skySocket = "/run/sky/sky.sock"

const (
	// skyTimeout is how long one question may take. A night takes sky a
	// noticeable part of a second of CPU, and longer on a busy machine.
	// Only the goroutine of nights.run waits for it.
	skyTimeout = 10 * time.Second
	// After a question with no answer, the operator asks again after
	// skyRetryFirst, and doubles the wait up to skyRetryLimit.
	skyRetryFirst = time.Second
	skyRetryLimit = 30 * time.Second
	// skyGrace is how long sky may give no answer before the operator
	// reports it. sky starts beside the operator, so the first questions
	// after a start can come before its socket is there.
	skyGrace = 10 * time.Second
	// keptNights limits the nights that the operator remembers for each
	// place. It needs the current one, and the nights of the SetUps that
	// began before an operator restart.
	keptNights = 32
)

// span is a part of time in which the next end of a night is the same:
// every moment from start until end. start is the end of the night
// before, or a moment after it.
type span struct{ start, end time.Time }

func (s span) contains(t time.Time) bool { return !t.Before(s.start) && t.Before(s.end) }

// nightQuestion asks for the first end of a night after a time. A zero
// after means the time at which the question is asked.
type nightQuestion struct {
	at    observatory.Location
	after time.Time
}

// nights knows when nights end. Its methods return at once.
type nights struct {
	client *sky.Client
	// changed is called after an answer, and when sky stops answering.
	changed func()
	logf    func(string, ...any)

	mu    sync.Mutex
	known map[observatory.Location][]knownNight
	// open holds the questions with no answer yet, and asked receives
	// when one is added.
	open  map[nightQuestion]bool
	asked chan struct{}
	// failing is since when sky gives no answer, and problem says why, once
	// that lasts for skyGrace.
	failing time.Time
	problem string
}

type knownNight struct {
	span
	noon time.Time
}

func newNights(client *sky.Client, changed func(), logf func(string, ...any)) *nights {
	return &nights{
		client: client, changed: changed, logf: logf,
		known: map[observatory.Location][]knownNight{},
		open:  map[nightQuestion]bool{}, asked: make(chan struct{}, 1),
	}
}

// dawnAfter returns the first end of a night after a time, at a site. It
// returns false when that isn't known yet, and then asks sky.
//
// It looks at one night at a time, and never searches ahead for the next
// astronomical dawn. Near the end of a high-latitude summer, tonight can
// have none while tomorrow night has one. A SetUp that lasted until that
// one would let a reservation start tomorrow evening on a telescope that
// is covered or put away.
func (n *nights) dawnAfter(after time.Time, site *observatory.Observatory) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, night := range n.known[site.Spec.Location] {
		if night.contains(after) {
			return night.end, true
		}
	}
	// The operator may have restarted since sky gave this answer, and sky
	// may be away now.
	if night := storedNight(site); night != nil && (span{night.NoonTime, night.EndTime}).contains(after) {
		return night.EndTime, true
	}
	n.ask(nightQuestion{site.Spec.Location, after})
	return time.Time{}, false
}

// storedNight returns the night in an Observatory's status, or nil when
// the status is older than the spec, because the edit may have moved the
// observatory.
func storedNight(site *observatory.Observatory) *observatory.Night {
	if site.Status.ObservedGeneration != site.Metadata.Generation {
		return nil
	}
	return site.Status.Night
}

// tonight returns the night that ends next at a site, for the status. When
// that isn't known, it returns the last night that is, and asks sky.
func (n *nights) tonight(site *observatory.Observatory) *observatory.Night {
	n.mu.Lock()
	defer n.mu.Unlock()
	last := storedNight(site)
	for _, night := range n.known[site.Spec.Location] {
		if last == nil || night.end.After(last.EndTime) {
			last = &observatory.Night{NoonTime: night.noon, EndTime: night.end}
		}
	}
	if last == nil || !time.Now().Before(last.EndTime) {
		n.ask(nightQuestion{at: site.Spec.Location})
	}
	return last
}

// trouble returns why sky gives no answer, or "" while it answers.
func (n *nights) trouble() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.problem
}

// ask adds a question for run. The caller holds n.mu.
func (n *nights) ask(q nightQuestion) {
	if n.open[q] {
		return
	}
	n.open[q] = true
	select {
	case n.asked <- struct{}{}:
	default:
	}
}

// run asks sky each open question until ctx ends. The timer spaces the
// tries while sky gives no answer, because nothing announces that its
// socket is back. While no question is open, run waits for one.
func (n *nights) run(ctx context.Context) {
	pause := skyRetryFirst
	for {
		var again <-chan time.Time
		stop := func() {}
		if n.askOpen(ctx) {
			pause = skyRetryFirst
		} else {
			again, stop = clock(time.Now().Add(pause))
			pause = min(2*pause, skyRetryLimit)
		}
		// While sky gives no answer, a new question waits for the timer too.
		asked := n.asked
		if again != nil {
			asked = nil
		}
		select {
		case <-ctx.Done():
			stop()
			return
		case <-asked:
		case <-again:
		}
	}
}

// askOpen asks each open question once, and returns whether every one has
// an answer. It stops at the first that sky gives none to, because the
// others would each wait for the same server.
func (n *nights) askOpen(ctx context.Context) bool {
	n.mu.Lock()
	var open []nightQuestion
	for q := range n.open {
		open = append(open, q)
	}
	n.mu.Unlock()
	var problem error
	answered := false
	for _, q := range open {
		night, err := n.answer(ctx, q)
		if ctx.Err() != nil {
			return true
		}
		if err != nil {
			problem = err
			if errors.Is(err, sky.ErrNoAnswer) {
				break
			}
			continue
		}
		answered = true
		n.mu.Lock()
		delete(n.open, q)
		kept := append(n.known[q.at], night)
		n.known[q.at] = kept[max(0, len(kept)-keptNights):]
		n.mu.Unlock()
	}
	if n.record(problem) || answered {
		n.changed()
	}
	return problem == nil
}

// record keeps why sky gives no answer, and returns whether trouble
// changed.
func (n *nights) record(err error) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	before := n.problem
	switch {
	case err == nil:
		n.failing, n.problem = time.Time{}, ""
	case n.failing.IsZero():
		n.failing = time.Now()
	case time.Since(n.failing) >= skyGrace:
		n.problem = err.Error()
	}
	switch {
	case before == "" && n.problem != "":
		n.logf("sky has given no answer for %s, and the operator asks again every %s: %v", duration(time.Since(n.failing)), duration(skyRetryLimit), err)
	case before != "" && n.problem == "":
		n.logf("sky answers again")
	}
	return before != n.problem
}

// answer asks sky for the first end of a night after a time.
//
// sky's night in the morning's twilight is the night that is passing, and
// its end can be before the time asked about, for example between
// astronomical dawn and sunrise. The answer is then the end of the next
// night, which sky gives for the noon after.
func (n *nights) answer(ctx context.Context, q nightQuestion) (knownNight, error) {
	after := q.after
	if after.IsZero() {
		after = time.Now()
	}
	night, err := n.nightOf(ctx, after, q.at)
	if err != nil {
		return knownNight{}, err
	}
	end := nightEnd(night)
	if end.After(after) {
		// Before the noon that the night's day begins at, after is in the
		// day of the night before, and that night is over.
		start := night.NoonBefore
		if after.Before(start) {
			start = after
		}
		return knownNight{span{start, end}, night.NoonBefore}, nil
	}
	next, err := n.nightOf(ctx, night.NoonAfter, q.at)
	if err != nil {
		return knownNight{}, err
	}
	return knownNight{span{end, nightEnd(next)}, next.NoonBefore}, nil
}

func (n *nights) nightOf(ctx context.Context, at time.Time, site observatory.Location) (sky.NightAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, skyTimeout)
	defer cancel()
	return n.client.Night(ctx, sky.NightQuestion{Time: at, Site: sky.Site{
		LatitudeDegrees: site.Latitude, LongitudeDegrees: site.Longitude, HeightMeters: site.Elevation,
	}})
}

// nightEnd returns when a night ends: at the first of astronomical dawn,
// nautical dawn, civil dawn, and sunrise that it has. In a high-latitude
// summer the sun stays above -18 degrees all night, so the night ends at a
// brighter dawn. When the sun rises through none of them, as under a
// midnight sun or in a polar night, the night ends at solar noon. It does
// not end at solar midnight, when the sky is darkest, because a
// reservation that waits for clouds to pass can still use the second half
// of a bright night.
func nightEnd(night sky.NightAnswer) time.Time {
	for _, limit := range []sky.Limit{night.Sun.Astronomical, night.Sun.Nautical, night.Sun.Civil, night.Sun.Horizon} {
		if !limit.Rises.IsZero() {
			return limit.Rises.UTC()
		}
	}
	return night.NoonAfter.UTC()
}

// nightCondition is the Observatory's NightKnown condition. While the
// first question is open and sky has not failed yet, it returns the
// stored condition, so an operator restart changes nothing.
func (n *nights) nightCondition(site *observatory.Observatory, night *observatory.Night) (observatory.Condition, bool) {
	if night != nil && time.Now().Before(night.EndTime) {
		return condition(observatory.ConditionNightKnown, observatory.ConditionTrue, observatory.ReasonNightAnswered,
			"The night ends at "+night.EndTime.UTC().Format(time.RFC3339)), true
	}
	if problem := n.trouble(); problem != "" {
		return condition(observatory.ConditionNightKnown, observatory.ConditionFalse, observatory.ReasonSkyNoAnswer,
			fmt.Sprintf("The container sky of observatory-operator's pod doesn't answer, so the operator doesn't know when the night ends. "+
				"Until it answers, a SetUp whose end isn't known doesn't expire, and no reservation starts that depends on one or that has waited for a requirement: %s", problem)), true
	}
	stored := conditionOf(site.Status.Conditions, observatory.ConditionNightKnown)
	return stored, stored.Type != ""
}
