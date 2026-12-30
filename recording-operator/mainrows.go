package main

// The rows of the main page from the top, and the digit of each one. The sound of an
// instrument comes first, and the Sequencers that play it are below it.

import (
	"cmp"
	"slices"
	"time"
)

// mainRow is a row of the main page: an input or a Sequencer. The two can have the same
// name.
type mainRow struct {
	input     *inputRow
	sequencer *sequencer
}

// id tells the rows of a page apart.
func (r mainRow) id() string {
	if r.sequencer != nil {
		return "sequencer " + r.sequencer.Metadata.Name
	}
	return "input " + r.input.id()
}

// id is the name of the first track. A track has one row, but an instrument can have the
// name of an input.
func (r inputRow) id() string {
	if len(r.tracks) == 0 {
		return ""
	}
	return r.tracks[0].name
}

// inOrder puts the Sequencers with these names first, in the order of the names. The
// others keep theirs. A name that no Sequencer has does nothing.
func inOrder(all []sequencer, names []string) []sequencer {
	place := func(s sequencer) int {
		if at := slices.Index(names, s.Metadata.Name); at >= 0 {
			return at
		}
		return len(names)
	}
	return slices.SortedStableFunc(slices.Values(all), func(a, b sequencer) int { return cmp.Compare(place(a), place(b)) })
}

// playsInto returns the tracks with the sound of a Sequencer. One with a selector can
// play anything, so nobody knows its tracks.
func (c clockFacts) playsInto(s sequencer) []string {
	at := slices.IndexFunc(c.returns, func(r synthesizerSound) bool {
		return len(r.tracks) > 0 && s.Spec.Plays.Synthesizer != "" && r.synthesizer == s.Spec.Plays.Synthesizer
	})
	if at < 0 {
		return nil
	}
	return c.returns[at].tracks
}

// allMainRows returns every row of the main page. Without the rows of the inputs, the
// Sequencers of one instrument are still together, because the screen puts them below its
// sound.
func (f facts) allMainRows() []mainRow {
	var rows []mainRow
	taken := map[string]bool{}
	below := func(sounds func(track string) bool) {
		for _, each := range f.clock.sequencers {
			if name := each.Metadata.Name; !taken[name] && slices.ContainsFunc(f.clock.playsInto(each), sounds) {
				taken[name] = true
				rows = append(rows, mainRow{sequencer: &each})
			}
		}
	}
	for _, each := range f.inputs {
		rows = append(rows, mainRow{input: &each})
		below(each.has)
	}
	for _, each := range f.clock.returns {
		below(func(track string) bool { return slices.Contains(each.tracks, track) })
	}
	for _, each := range f.clock.sequencers {
		if !taken[each.Metadata.Name] {
			rows = append(rows, mainRow{sequencer: &each})
		}
	}
	return rows
}

// mainRows returns the rows that the keys can light and mute.
func (f facts) mainRows() []mainRow {
	return slices.DeleteFunc(f.allMainRows(), func(r mainRow) bool { return r.input != nil && !r.input.mutable() })
}

// rowNumbers has the rows of the main page by their digits. A digit stays with its row
// while the page is open: somebody has it in mind, and the wrong one mutes somebody else.
type rowNumbers struct {
	// kept is nil until the rows have been the same for rowsSettle.
	kept []string
	// latest are the rows before that, and since is when they last changed.
	latest []string
	since  time.Time
}

// rowsSettle is how long the watches of a program that just began can take to show every
// row.
const rowsSettle = 5 * time.Second

// numbered returns the ids of the rows by their digits. A new row gets the next digit, and
// the one of a row that is gone stays free.
func (p *pages) numbered(f facts) []string {
	numbers := slices.Clone(p.numbers.kept)
	for _, row := range f.mainRows() {
		if !slices.Contains(numbers, row.id()) {
			numbers = append(numbers, row.id())
		}
	}
	return numbers
}

// keepNumbers remembers the digits while somebody can see them. A room that can't start a
// session has another page, but one that is being recorded keeps its rows without its mixer.
func (p *pages) keepNumbers(f facts) {
	if p.pageID() != pageMain || f.dark || f.room.blocked && !f.room.records() {
		p.numbers = rowNumbers{}
		return
	}
	n, now := &p.numbers, p.numbered(f)
	if n.kept == nil && !slices.Equal(n.latest, now) {
		n.latest, n.since = now, f.now
	}
	if n.kept != nil || f.now.Sub(n.since) >= rowsSettle {
		n.kept = now
	}
}

// numberedRow returns the row with a digit, from 0, and false when it is gone.
func (p *pages) numberedRow(f facts, number int) (mainRow, bool) {
	rows, numbers := f.mainRows(), p.numbered(f)
	at := slices.IndexFunc(rows, func(r mainRow) bool { return number < len(numbers) && r.id() == numbers[number] })
	if at < 0 {
		return mainRow{}, false
	}
	return rows[at], true
}
