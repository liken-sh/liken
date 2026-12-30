package main

// What becomes of a loop that somebody taught, or gave up, until the Recorder has it. The
// API server can refuse a write or not answer. The page then goes on with the loop as it
// has to be, and writes it again after a pause.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// firstLoopPause is the pause after the first write that failed. Each later one is
	// twice as long, up to longestLoopPause.
	firstLoopPause   = time.Second
	longestLoopPause = 30 * time.Second
)

// endedTeaching is the loop as it has to be after somebody taught one. The Recorder can
// still say that they teach it, from the bar in of.
type endedTeaching struct {
	of   recording.LoopBegin
	loop recording.Loop
	// before has the bars of the Recorder at that time.
	before []string
}

// loopSaving is what the page knows about its writes of the loop.
type loopSaving struct {
	ended *endedTeaching
	// failures counts the writes in a row that failed. Until againAt, the page writes
	// nothing by itself.
	failures int
	againAt  time.Time
	// says is the complaint of the page about them, and pressed the one about a J that was
	// refused beside them.
	says, pressed string
}

// failed takes a write that changed nothing.
func (s *loopSaving) failed(now time.Time) {
	pause := firstLoopPause << min(s.failures, 10)
	s.failures++
	s.againAt = now.Add(min(pause, longestLoopPause))
}

// waits reports whether the page has to keep quiet after a failure.
func (s *loopSaving) waits(now time.Time) bool { return now.Before(s.againAt) }

// due returns the time until the next try, and false when nothing failed.
func (s *loopSaving) due(now time.Time) (time.Duration, bool) {
	return max(s.againAt.Sub(now), time.Millisecond), s.waits(now)
}

// loopNow returns the loop as the page shows it and as the keys change it.
func (p *pages) loopNow(f facts) recording.Loop {
	loop := f.clock.loopNow()
	if ended := p.saving.ended; ended != nil && loop.Learn != nil && loop.Learn.LoopBegin == ended.of {
		return ended.loop
	}
	return loop
}

// endTeachingWith ends the teaching of a loop for good, whatever becomes of the write.
func (p *pages) endTeachingWith(f facts, of recording.LoopBegin, loop recording.Loop) {
	p.taught = nil
	p.saving.ended = &endedTeaching{of: of, loop: loop, before: f.clock.loopNow().Bars}
	p.writeLoop(loop)
}

// followSaving writes the loop again that the Recorder doesn't have, and forgets it when
// the Recorder has it.
func (p *pages) followSaving(f facts) {
	ended, now := p.saving.ended, f.clock.loopNow()
	switch {
	case ended == nil || f.clock.unwritten:
	case now.Learn == nil || now.Learn.LoopBegin != ended.of:
		p.saving.ended = nil
	case !slices.Equal(now.Bars, ended.before):
		// Somebody else wrote these bars since then, so they stay, and only the teaching ends.
		now.Learn = nil
		p.endTeachingWith(f, ended.of, now)
	case !p.saving.waits(f.now):
		p.writeLoop(ended.loop)
	}
}
