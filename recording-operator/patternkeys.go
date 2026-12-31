package main

// The brackets, which change what the Sequencers play. The programs of a room go
// together: a bass has patterns with the names of the drum patterns that they are for.
// So one press takes every program along that plays the same pattern and has the next
// one too.

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// patternTarget returns the Sequencer whose list the brackets go through, and nil when
// it has no other pattern. A selected one changes alone. Otherwise it is the one that
// was changed last, or the first one with patterns of a style, because these are the
// ones that a person chooses among. A click has none, so it never changes in place of
// drums that have no pattern in this meter. The drums are what a room plays to, so one
// on their channel comes before the others.
func (p *pages) patternTarget(f facts) (target *sequencer, alone bool) {
	all, tempo := f.clock.sequencers, f.clock.tempo()
	styles := slices.ContainsFunc(all, sequencer.hasStyles)
	var first *sequencer
	for index := range all {
		each := &all[index]
		_, others := each.anotherPattern(tempo, 1)
		switch {
		case p.sequencer == each.Metadata.Name && !others:
			return nil, true
		case p.sequencer == each.Metadata.Name:
			return each, true
		case !others:
			continue
		case p.clock.changed == each.Metadata.Name:
			target = each
		case each.hasStyles() == styles && (first == nil || each.isOnDrums() && !first.isOnDrums()):
			first = each
		}
	}
	return cmp.Or(target, first), false
}

// movesTo returns the pattern that a bracket goes to, and the Sequencers that play it
// then, the target first.
func (p *pages) movesTo(f facts, by int, style bool) (string, []sequencer) {
	target, alone := p.patternTarget(f)
	if target == nil {
		return "", nil
	}
	tempo := f.clock.tempo()
	next, _ := target.anotherPattern(tempo, by)
	if style {
		if first, has := target.anotherStyle(tempo, by); has {
			next = first
		}
	}
	moves := []sequencer{*target}
	if alone {
		return next, moves
	}
	for _, each := range f.clock.sequencers {
		if each.Metadata.Name != target.Metadata.Name && each.pattern(tempo) == target.pattern(tempo) && each.has(next, tempo) {
			moves = append(moves, each)
		}
	}
	return next, moves
}

// isOnDrums reports whether it plays the channel that drums have by an old custom.
func (s sequencer) isOnDrums() bool { return s.Spec.Plays.Channel == 10 }

func (s sequencer) hasStyles() bool {
	return slices.ContainsFunc(s.Status.Patterns, func(p sequencerPattern) bool { return p.Style != "" })
}

func (s sequencer) has(pattern string, tempo recording.Tempo) bool {
	return slices.ContainsFunc(s.fitting(tempo), func(p sequencerPattern) bool { return p.Name == pattern })
}

func (p *pages) changePattern(by int) action {
	return func(f facts, k keyPress) {
		next, moves := p.movesTo(f, by, k.shift)
		for index, each := range moves {
			if index == 0 {
				p.clock.changed = each.Metadata.Name
			}
			p.do(writeSequencer{Name: each.Metadata.Name, UID: each.Metadata.UID, Fields: map[string]any{"pattern": next}})
		}
	}
}

// patternHelp says whose pattern the brackets change.
func (p *pages) patternHelp(f facts) string {
	_, moves := p.movesTo(f, 1, false)
	switch len(moves) {
	case 0:
		return "the pattern before or after"
	case 1:
		return "another pattern for " + moves[0].Metadata.Name
	case 2:
		return "another pattern for " + moves[0].Metadata.Name + " and " + moves[1].Metadata.Name
	}
	return "another pattern for " + moves[0].Metadata.Name + " and " + strconv.Itoa(len(moves)-1) + " others"
}

// patternAdvice adds to a trouble with a pattern which keys get the Sequencer to play.
func (p *pages) patternAdvice(f facts, s sequencer, trouble string) string {
	tempo := f.clock.tempo()
	if len(s.fitting(tempo)) == 0 {
		if f.clock.heard().goes() {
			return "has no pattern in " + meterOf(tempo) + ": press R for another meter"
		}
		return "has no pattern in " + meterOf(tempo) + ": press J, and then R for another meter"
	}
	press := "select this row, and press ]"
	if _, moves := p.movesTo(f, 1, false); slices.ContainsFunc(moves, func(m sequencer) bool { return m.Metadata.Name == s.Metadata.Name }) {
		press = "press ] for another"
	}
	return trouble + ": " + press
}
