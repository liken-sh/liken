package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// hitsLate hits the pad for space, does the keys, and hands the hit on after them, through
// the queue of the real keys.
func (e *evening) hitsLate(keys ...string) {
	q := newKeyQueue()
	open := func() { q.want(e.p.id(), []uint16{spaceBar}) }
	pass := func() { time.Sleep(100 * time.Millisecond); e.wait(100 * time.Millisecond) }
	open()
	pass()
	hit := keyNamed("space")
	hit.pad, hit.at = true, time.Now()
	early := e.f.now.Sub(hit.at)
	pass()
	for _, key := range keys {
		e.key(key)
		open()
		pass()
	}
	q.add(hit)
	hit, _ = q.next()
	hit.at = hit.at.Add(early)
	e.carry(e.p.press(e.f, hit))
}

func TestALateHitCountsForThePageWhereItWas(t *testing.T) {
	for name, c := range map[string]struct {
		before, keys []string
		sessions     int
	}{
		"the live view, then the songs and back": {nil, []string{"enter", "esc"}, 1},
		"the live view, then a bar and a letter": {nil, []string{"right", "f"}, 1},
		"the songs, then back":                   {[]string{"enter"}, []string{"esc"}, 0},
		"the songs, then back and a bar":         {[]string{"enter"}, []string{"esc", "right"}, 0},
		"a song, then back to the live view":     {[]string{"enter", "enter"}, []string{"esc", "esc"}, 0},
		"a song, then back and a bar":            {[]string{"enter", "enter"}, []string{"esc", "esc", "right"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := withLoop(t, "Am")
				e.key(c.before...)
				e.hitsLate(c.keys...)
				if got := len(effectsOf[pressRoom](e)); got != c.sessions {
					t.Errorf("the hit started %d sessions, want %d", got, c.sessions)
				}
			})
		})
	}
}
