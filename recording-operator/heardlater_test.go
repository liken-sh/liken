package main

import (
	"testing"
	"time"
)

// at is a time in the test, in seconds after its start.
func at(seconds float64) time.Time {
	return time.Unix(1_000_000, 0).Add(time.Duration(seconds * float64(time.Second)))
}

const splitDelay = 6500 * time.Millisecond

// sentAt says what a player hears at a time: when the phone sent it, in seconds.
func sentAt(h *heardLater, now float64) any {
	_, sent, ok := h.at(at(now))
	if !ok {
		return "nothing"
	}
	return sent.Sub(at(0)).Seconds()
}

func TestWhatAPlayerHearsOfThePhone(t *testing.T) {
	t.Parallel()
	split := func(h *heardLater) { h.take(splitDelay, at(0)) }
	direct := func(h *heardLater) { h.take(0, at(0)) }
	cases := []struct {
		name string
		act  []func(*heardLater)
		// heard is what they hear at each time.
		heard map[float64]any
	}{
		{"nobody said it", nil, map[float64]any{0: "nothing", 10: "nothing"}},
		{"the phone itself", []func(*heardLater){direct}, map[float64]any{0: 0.0, 10: 10.0}},
		{"the split song", []func(*heardLater){split}, map[float64]any{0: -6.5, 10: 3.5}},
		{"a delay that the splitter rounds in two ways", []func(*heardLater){split, func(h *heardLater) { h.take(6400*time.Millisecond, at(5)) }},
			map[float64]any{4: -2.5, 6: -0.5}},
		{"from the split song to the phone", []func(*heardLater){split, func(h *heardLater) { h.take(0, at(20)) }},
			map[float64]any{19: 12.5, 20: 20.0, 21: 21.0}},
		{"from the phone to the split song", []func(*heardLater){direct, func(h *heardLater) { h.take(splitDelay, at(20)) }},
			map[float64]any{19: 19.0, 20: "nothing", 26: "nothing", 26.5: 20.0, 30: 23.5}},
		{"there and back within the delay", []func(*heardLater){direct, func(h *heardLater) { h.take(splitDelay, at(20)) }, func(h *heardLater) { h.take(0, at(22)) }},
			map[float64]any{19: 19.0, 21: "nothing", 22: 22.0, 27: 27.0}},
		{"a step that was too slow", []func(*heardLater){split, func(h *heardLater) { h.lose(at(20)) }, func(h *heardLater) { h.take(8500*time.Millisecond, at(22)) }},
			map[float64]any{19: 12.5, 21: "nothing", 22: 13.5, 23: 14.5}},
		{"a song that the splitter skips", []func(*heardLater){split, func(h *heardLater) { h.lose(at(20)) }, func(h *heardLater) { h.take(splitDelay, at(40)) }},
			map[float64]any{19.9: 13.4, 30: "nothing", 40: 33.5}},
		{"a splitter that is gone", []func(*heardLater){split, func(h *heardLater) { h.lose(at(20)); h.lose(at(25)) }},
			map[float64]any{19: 12.5, 21: "nothing", 60: "nothing"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var h heardLater
			for _, act := range c.act {
				act(&h)
			}
			for now, want := range c.heard {
				if got := sentAt(&h, now); got != want {
					t.Errorf("at %g s they hear what the phone sent at %v, want %v", now, got, want)
				}
			}
		})
	}
}

// A chord of the past keeps the time at which somebody heard it, also when the delay is
// another one since then.
func TestWhenAPlayerHeardAChord(t *testing.T) {
	t.Parallel()
	var h heardLater
	h.take(0, at(0))
	h.take(splitDelay, at(20))
	h.take(0, at(40))
	cases := []struct {
		name           string
		from, to       float64
		heard, heardTo float64
		nobody         bool
	}{
		{name: "from the phone", from: 10, to: 12, heard: 10, heardTo: 12},
		{name: "from the splitter", from: 22, to: 24, heard: 28.5, heardTo: 30.5},
		{name: "across the switch to the splitter", from: 18, to: 22, heard: 26.5, heardTo: 28.5},
		{name: "never, because the switch skipped it", from: 34, to: 39, nobody: true},
		{name: "only its end", from: 34, to: 42, heard: 40, heardTo: 42},
	}
	for _, c := range cases {
		from, to, ok := h.heard(at(c.from), at(c.to))
		if ok == c.nobody || ok && (!from.Equal(at(c.heard)) || !to.Equal(at(c.heardTo))) {
			t.Errorf("%s: heard from %v to %v (%v), want %g to %g", c.name, from.Sub(at(0)), to.Sub(at(0)), ok, c.heard, c.heardTo)
		}
	}
}

func TestOldStretchesAreForgotten(t *testing.T) {
	t.Parallel()
	var h heardLater
	for index := range 1000 {
		h.take(time.Duration(index%2)*splitDelay, at(float64(index*20)))
	}
	if len(h.spans) > 32 {
		t.Errorf("%d stretches are kept, want those of ten minutes", len(h.spans))
	}
}
