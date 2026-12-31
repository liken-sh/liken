package main

// When a player hears what the phone sends. Without the splitter that is at once. With it,
// the song comes some seconds later, and that delay changes: the splitter can be too slow
// for a moment, it gets faster again in a silence, and somebody switches between the split
// song and the phone in the middle of a song.

import "time"

const (
	// delayStep is the smallest change of the delay that counts. The splitter rounds it to
	// a tenth of a second.
	delayStep = 150 * time.Millisecond

	// spansKept is for how long after its end a stretch of the song is remembered. The
	// chords of the past are from the last minutes.
	spansKept = 10 * time.Minute
)

// heardLater has the stretches of the phone's sound that a player hears with one delay each,
// the oldest first. All times are when the phone sent the sound.
type heardLater struct{ spans []heardSpan }

type heardSpan struct {
	// to is zero while the stretch goes on.
	from, to time.Time
	delay    time.Duration
}

func (s heardSpan) has(sent time.Time) bool {
	return !sent.Before(s.from) && (s.to.IsZero() || sent.Before(s.to))
}

// lose ends what a player hears now. Nobody can say when they hear the rest, or whether.
func (h *heardLater) lose(now time.Time) {
	last := len(h.spans) - 1
	if last < 0 || !h.spans[last].to.IsZero() {
		return
	}
	if h.spans[last].to = now.Add(-h.spans[last].delay); !h.spans[last].to.After(h.spans[last].from) {
		h.spans = h.spans[:last]
	}
}

// take says that from now on, a player hears the phone this much later. What they heard before
// stays as it was. When the new delay is longer, the song goes on where it stopped. When it's
// shorter, they never hear the part in between.
func (h *heardLater) take(delay time.Duration, now time.Time) { h.takeSince(time.Time{}, delay, now) }

// takeSince is take for a splitter that heard nothing before a time. Whatever the phone sent
// earlier, nobody will hear.
func (h *heardLater) takeSince(since time.Time, delay time.Duration, now time.Time) {
	if last := len(h.spans) - 1; last >= 0 && h.spans[last].to.IsZero() && (h.spans[last].delay-delay).Abs() < delayStep {
		return
	}
	h.lose(now)
	from := now.Add(-delay)
	if from.Before(since) {
		from = since
	}
	for len(h.spans) > 0 && now.Sub(h.spans[0].to) > spansKept {
		h.spans = h.spans[1:]
	}
	if last := len(h.spans) - 1; last >= 0 && h.spans[last].to.After(from) {
		from = h.spans[last].to
	}
	h.spans = append(h.spans, heardSpan{from: from, delay: delay})
}

// lost reports whether nobody knows when a player hears what the phone sends now.
func (h *heardLater) lost() bool { return len(h.spans) == 0 || !h.spans[len(h.spans)-1].to.IsZero() }

// at returns the stretch that a player hears now, and when the phone sent the sound. It
// returns false when they hear nothing of the phone.
func (h *heardLater) at(now time.Time) (heardSpan, time.Time, bool) {
	for index := len(h.spans) - 1; index >= 0; index-- {
		if sent := now.Add(-h.spans[index].delay); h.spans[index].has(sent) {
			return h.spans[index], sent, true
		}
	}
	return heardSpan{}, time.Time{}, false
}

// soon returns the stretch that a player begins to hear after a silence, as after a switch
// from the phone to the split song.
func (h *heardLater) soon(now time.Time) (heardSpan, bool) {
	last := len(h.spans) - 1
	if last < 0 || !h.spans[last].to.IsZero() || !h.spans[last].from.After(now.Add(-h.spans[last].delay)) {
		return heardSpan{}, false
	}
	return h.spans[last], true
}

// heard returns when a player heard a part of the phone's sound. It returns false when they
// didn't hear any of it.
func (h *heardLater) heard(from, to time.Time) (time.Time, time.Time, bool) {
	for index := len(h.spans) - 1; index >= 0; index-- {
		span := h.spans[index]
		if !to.After(span.from) || !span.to.IsZero() && !from.Before(span.to) {
			continue
		}
		if from.Before(span.from) {
			from = span.from
		}
		if !span.to.IsZero() && to.After(span.to) {
			to = span.to
		}
		return from.Add(span.delay), to.Add(span.delay), true
	}
	return time.Time{}, time.Time{}, false
}
