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
	"maps"
	"slices"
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
	// refusedPause is how long the operator leaves a question alone after
	// sky refused it. sky refuses the same question each time, but the
	// question about the present night changes with the clock. A machine
	// that starts with no clock of its own asks about 1970 until NTP sets
	// the time.
	refusedPause = 30 * time.Second
	// farthestEnd is over the longest time from any moment to the next end
	// of a night. That time is 24 hours and some minutes on most days. On
	// the first day of a midnight sun, the end moves from a sunrise near
	// midnight to the next noon, about 36 hours later. A night that ends
	// later than this comes from a wrong answer or a wrong clock.
	farthestEnd = 48 * time.Hour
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

// nightQuestion asks for the first end of a night after a time.
type nightQuestion struct {
	at    observatory.Location
	after time.Time
	// present means the time at which the question is asked, in place of
	// after. The zero time can't mean that, because a client can write it
	// as the lastTransitionTime of a SetUp.
	present bool
}

// endAfter is the question for the first end of a night after a time. The
// questions are the keys of maps, and one moment in two time.Locations is
// two keys. So the time is in UTC, and has no monotonic clock reading.
func endAfter(after time.Time, site *observatory.Observatory) nightQuestion {
	return nightQuestion{at: site.Spec.Location, after: after.Round(0).UTC()}
}

func presentNight(site *observatory.Observatory) nightQuestion {
	return nightQuestion{at: site.Spec.Location, present: true}
}

// String names the night for a log line.
func (q nightQuestion) String() string {
	if q.present {
		return "the present night"
	}
	return "the night of " + q.after.Format(time.RFC3339)
}

// refusal is sky's reason to refuse a question, and when the operator may
// ask that question again.
type refusal struct {
	reason string
	again  time.Time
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
	// refused holds the questions that sky refused. They are not open, so
	// they hold up no other question.
	refused map[nightQuestion]refusal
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
		refused: map[nightQuestion]refusal{},
	}
}

// dawnAfter returns the first end of a night after a time, at a site. It
// returns false when that isn't known yet, and then asks sky.
//
// When sky refuses the question and the time is long ago, the night is over
// all the same. sky knows no time before 1973, and a client that leaves the
// lastTransitionTime of a SetUp at its zero value asks about the year 1.
// The returned time is then the latest at which that night can have ended.
//
// It looks at one night at a time, and never searches ahead for the next
// astronomical dawn. Near the end of a high-latitude summer, tonight can
// have none while tomorrow night has one. A SetUp that lasted until that
// one would let a reservation start tomorrow evening on a telescope that
// is covered or put away.
func (n *nights) dawnAfter(after time.Time, site *observatory.Observatory) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if end, known := n.knownEnd(after, site); known {
		return end, true
	}
	q := endAfter(after, site)
	if latest := q.after.Add(farthestEnd); n.refused[q].reason != "" && !time.Now().Before(latest) {
		return latest, true
	}
	n.ask(q)
	return time.Time{}, false
}

// storedNight returns the night in an Observatory's status. It returns nil
// when the status is older than the spec, because the edit may have moved
// the observatory, and when the night ends too far ahead to be one of this
// clock's.
func storedNight(site *observatory.Observatory) *observatory.Night {
	night := site.Status.Night
	if night == nil || site.Status.ObservedGeneration != site.Metadata.Generation || night.EndTime.After(time.Now().Add(farthestEnd)) {
		return nil
	}
	return night
}

// candidates returns every night that the operator knows at a site. The
// one in the status is among them, because the operator may have restarted
// since sky gave that answer, and sky may be away now. The caller holds
// n.mu.
func (n *nights) candidates(site *observatory.Observatory) []knownNight {
	known := n.known[site.Spec.Location]
	if stored := storedNight(site); stored != nil {
		return append(slices.Clone(known), knownNight{span{stored.NoonTime, stored.EndTime}, stored.NoonTime})
	}
	return known
}

// knownEnd returns the end of the night that a time is in, and false when
// the operator doesn't know that night. The caller holds n.mu.
func (n *nights) knownEnd(at time.Time, site *observatory.Observatory) (time.Time, bool) {
	for _, night := range n.candidates(site) {
		if night.contains(at) {
			return night.end, true
		}
	}
	return time.Time{}, false
}

// tonight returns the night that ends next at a site, for the status. When
// that isn't known, it returns the last night that is, and asks sky.
//
// The operator can know a later night and not this one, after a client
// whose clock is ahead wrote a SetUp. So tonight also asks sky when no
// night that it knows contains the present moment.
func (n *nights) tonight(site *observatory.Observatory) *observatory.Night {
	n.mu.Lock()
	defer n.mu.Unlock()
	candidates := n.candidates(site)
	now := time.Now()
	var next, last *knownNight
	sure := false
	for i := range candidates {
		night := &candidates[i]
		sure = sure || night.contains(now)
		switch {
		case !night.end.After(now):
			if last == nil || night.end.After(last.end) {
				last = night
			}
		case night.end.After(now.Add(farthestEnd)):
			// The operator's clock was ahead when it asked for this one.
		case next == nil || night.end.Before(next.end):
			next = night
		}
	}
	if !sure {
		n.ask(presentNight(site))
	}
	if next == nil {
		next = last
	}
	if next == nil {
		return nil
	}
	return &observatory.Night{NoonTime: next.noon, EndTime: next.end}
}

// presentEnd returns when the night of the present moment ends, and false
// when the operator doesn't know. It asks nothing, because tonight does.
func (n *nights) presentEnd(site *observatory.Observatory) (time.Time, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.knownEnd(time.Now(), site)
}

// refusalOf returns why sky refused a question, or "" when it didn't.
func (n *nights) refusalOf(q nightQuestion) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.refused[q].reason
}

// trouble returns why sky gives no answer, or "" while it answers. A
// refusal is an answer.
func (n *nights) trouble() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.problem
}

// ask adds a question for run, unless sky refused it a moment ago. The
// caller holds n.mu.
func (n *nights) ask(q nightQuestion) {
	if n.open[q] || time.Now().Before(n.refused[q].again) {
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
//
// run doesn't ask a refused question again by itself, because the SetUp
// that it was about can be gone. After refusedPause it calls changed, and
// whoever still needs the answer asks again.
func (n *nights) run(ctx context.Context) {
	pause := skyRetryFirst
	for {
		answers := n.askOpen(ctx)
		asked, again := n.asked, n.nextPauseEnd()
		if answers {
			pause = skyRetryFirst
		} else {
			// A new question waits for the timer too.
			asked, again = nil, time.Now().Add(pause)
			pause = min(2*pause, skyRetryLimit)
		}
		timer, stop := clock(again)
		select {
		case <-ctx.Done():
			stop()
			return
		case <-asked:
		case <-timer:
			if answers {
				n.changed()
			}
		}
		stop()
	}
}

// nextPauseEnd returns when the operator may first ask a refused question
// again, or the zero time when no pause is still to end.
func (n *nights) nextPauseEnd() time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	var next time.Time
	for _, r := range n.refused {
		next = earlier(next, r.again)
	}
	return next
}

// askOpen asks each open question once, and returns whether sky answers. It
// stops at the first question that sky gives no answer to, because the
// others would each wait for the same server.
func (n *nights) askOpen(ctx context.Context) bool {
	n.mu.Lock()
	open := slices.Collect(maps.Keys(n.open))
	n.mu.Unlock()
	var problem error
	settled := false
	for _, q := range open {
		night, err := n.answer(ctx, q)
		if ctx.Err() != nil {
			return true
		}
		if refused, ok := errors.AsType[*sky.RefusedError](err); ok {
			n.refuse(q, refused.Reason)
		} else if err != nil {
			problem = err
			break
		} else {
			n.keep(q, night)
		}
		settled = true
	}
	if n.record(problem) || settled {
		n.changed()
	}
	return problem == nil
}

// keep adds the answer to a question.
func (n *nights) keep(q nightQuestion, night knownNight) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.open, q)
	delete(n.refused, q)
	kept := append(n.known[q.at], night)
	n.known[q.at] = kept[max(0, len(kept)-keptNights):]
}

// refuse closes a question that sky refused.
func (n *nights) refuse(q nightQuestion, reason string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.open, q)
	now := time.Now()
	if n.refused[q].reason == "" {
		n.logf("sky refused to say when %s ends, and the operator asks again after %s if it still needs the answer: %s", q, duration(refusedPause), reason)
	}
	// A question that nobody asked again after its pause is about an object
	// that is gone.
	maps.DeleteFunc(n.refused, func(_ nightQuestion, r refusal) bool { return now.Sub(r.again) > refusedPause })
	n.refused[q] = refusal{reason, now.Add(refusedPause)}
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
		n.logf("sky has given no answer for %s, and the operator asks again at most %s after each try: %v", duration(time.Since(n.failing)), duration(skyRetryLimit), err)
	case before != "" && n.problem == "":
		n.logf("sky answers again")
	}
	return before != n.problem
}

// answer asks sky for the first end of a night after a time. An answer
// about another night is no answer. The operator would keep it, find that
// it still doesn't know the night that it needs, and ask again at once.
func (n *nights) answer(ctx context.Context, q nightQuestion) (knownNight, error) {
	after := q.after
	if q.present {
		after = time.Now()
	}
	night, err := n.nightAfter(ctx, after, q.at)
	if err == nil && (!night.contains(after) || night.end.Sub(night.start) > farthestEnd) {
		return knownNight{}, fmt.Errorf("%w to the question night: the night that ends at %s is not the night of %s",
			sky.ErrNoAnswer, night.end.Format(time.RFC3339), after.UTC().Format(time.RFC3339))
	}
	return night, err
}

// nightAfter returns the night whose end is the first after a time.
//
// sky's night in the morning's twilight is the night that is passing, and
// its end can be before the time asked about, for example between
// astronomical dawn and sunrise. The answer is then the end of the next
// night, which sky gives for the noon after.
func (n *nights) nightAfter(ctx context.Context, after time.Time, at observatory.Location) (knownNight, error) {
	night, err := n.nightOf(ctx, after, at)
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
	next, err := n.nightOf(ctx, night.NoonAfter, at)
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

// unknownNight says in the NightKnown condition what the operator does
// while it doesn't know when the night ends.
const unknownNight = "Until it answers, a SetUp whose end isn't known doesn't expire, and no reservation starts that depends on one or that has waited for a requirement"

// nightCondition is the Observatory's NightKnown condition. It is about the
// night of the present moment. tonight can return a later one while sky is
// away, and a True for that one would hide that sky doesn't answer. While the
// first question is open and sky has not failed yet, it returns the
// stored condition, so an operator restart changes nothing.
func (n *nights) nightCondition(site *observatory.Observatory) (observatory.Condition, bool) {
	if end, known := n.presentEnd(site); known {
		return condition(observatory.ConditionNightKnown, observatory.ConditionTrue, observatory.ReasonNightAnswered,
			"The night ends at "+end.UTC().Format(time.RFC3339)), true
	}
	if reason := n.refusalOf(presentNight(site)); reason != "" {
		return condition(observatory.ConditionNightKnown, observatory.ConditionFalse, observatory.ReasonSkyRefused,
			"The container sky of observatory-operator's pod refused to say when the night ends, so the operator doesn't know. "+unknownNight+": "+reason), true
	}
	if problem := n.trouble(); problem != "" {
		return condition(observatory.ConditionNightKnown, observatory.ConditionFalse, observatory.ReasonSkyNoAnswer,
			"The container sky of observatory-operator's pod doesn't answer, so the operator doesn't know when the night ends. "+unknownNight+": "+problem), true
	}
	stored := conditionOf(site.Status.Conditions, observatory.ConditionNightKnown)
	return stored, stored.Type != ""
}
