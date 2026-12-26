package main

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// TestThePauseBetweenQuestionsInVain has nodes that answer until the object is deleted, and
// not after it.
func TestThePauseBetweenQuestionsInVain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &otherAgent{up: true, told: true, link: 1, holds: map[uid]holding{{1}: {Durable: true}}}
		a := &nodeAgent{others: map[string]*otherAgent{"b": b}, cfg: agentConfig{Pace: agentPace{}.orDefaults()}}
		d := &database{agent: a, uid: uid{1}, facts: facts{Peers: map[string]bool{"b": true, "c": true, "d": false}}, publish: make(chan struct{}, 1)}
		asks := func(after time.Duration) {
			t.Helper()
			a.askedInVain(d)
			d.facts.Unwanted = true
			equal(t, time.Until(d.asksAgainAt()), after)
			time.Sleep(after - 1)
			equal(t, d.asksAgainAt().IsZero(), false)
			equal(t, len(d.publish), 0)
			time.Sleep(1)
			synctest.Wait()
			equal(t, d.asksAgainAt().IsZero(), true)
			equal(t, len(d.publish), 1)
			<-d.publish
		}
		for _, minutes := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
			asks(minutes * time.Minute)
		}

		for _, change := range []func(){
			func() { b.link = 2 },
			func() { b.up = false },
			func() { delete(d.facts.Peers, "c") },
			func() { d.facts.Peers["d"] = true },
		} {
			a.askedInVain(d)
			equal(t, d.asksAgainAt().IsZero(), false)
			change()
			equal(t, d.asksAgainAt().IsZero(), true)
		}
		asks(time.Minute) // The links are others than before.

		// Somebody used the copy since, and deleted the object again.
		d.facts.Unwanted = false
		asks(time.Minute)
	})
}

// TestOnlyTheNodesThatAnsweredCount has three durable nodes that all have everything, and
// two are enough. One of the two that answered goes away, and the third one only looks as
// if it were there.
func TestOnlyTheNodesThatAnsweredCount(t *testing.T) {
	t.Parallel()
	_, a := aCopyToDelete(t, "a", quick.Decide, "d-keeper")
	eventually(t, "a has compared with all of them", func() bool {
		return !slices.ContainsFunc([]string{"b-keeper", "c-keeper", "d-keeper"}, func(peer string) bool { done, _ := a.compared(peer); return !done })
	})
	var before, after answers
	done := make(chan struct{})
	a.ask(func(l *live) (err error) {
		defer close(done)
		l.removalAsked = l.clock.now()
		for _, peer := range []string{"b-keeper", "c-keeper"} {
			l.compared[peer] = comparison{begun: l.clock.now(), given: true}
		}
		if before, err = l.removalAnswers(); err != nil {
			return err
		}
		if _, err := l.copy.Disconnected(l.clock.now(), "c-keeper"); err != nil {
			return err
		}
		after, err = l.removalAnswers()
		return err
	})
	<-done
	equal(t, before.held, true)
	equal(t, strings.Join(before.waits, " "), "d-keeper")
	equal(t, after.enough, true)
	equal(t, after.held, false)
}

// TestOnlyFreshAnswersEndADeletion has links that make the copy safe to remove. The
// operator deletes the object for the reason DeletedBefore.
func TestOnlyFreshAnswersEndADeletion(t *testing.T) {
	a := &nodeAgent{state: newState(t), space: &space{free: func(string) (int64, error) { return math.MaxInt64 / 2, nil }}}
	d := &database{agent: a, uid: mustUID(databaseUID)}
	for _, tc := range []struct {
		name    string
		answers answers
		pause   time.Time
		want    string
	}{
		{"one has not answered", answers{copies: 2, waits: []string{"c"}}, time.Time{}, "False WaitingForAnswers"},
		{"they lack a row", answers{copies: 2, enough: true}, time.Time{}, "False NotHeldElsewhere"},
		{"in the pause", answers{copies: 2, enough: true, held: true}, time.Now().Add(time.Hour), "False WaitingForAnswers"},
		{"they have everything", answers{copies: 2, enough: true, held: true}, time.Time{}, "True DeletedBefore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list, _ := d.conditions(shown{open: true, measured: true, safe: true, unwanted: true, answers: tc.answers, asksAgain: tc.pause})
			c, _ := conditions.Find(list, sqlite.SafeToRemove)
			equal(t, string(c.Status)+" "+c.Reason, tc.want)
		})
	}
}
