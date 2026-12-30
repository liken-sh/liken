package main

// What stays of an attempt: which inputs it has, and which stretches of the files.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// decay is what stays of a take after its last sound.
const decay = 100 * time.Millisecond

// heardRows are the rows of a take, and the ones that sounded beside it.
type heardRows struct{ take, also []string }

func (h heardRows) all() []string { return append(slices.Clone(h.take), h.also...) }

// played returns the rows that somebody played in an attempt. The first list is
// the take, and the second one what sounded beside it. inside asks for what came
// after the place of the take, and otherwise it is what came before.
func (r *run) played(f facts, inside bool) (rows, also []string) {
	rows, also = r.who(f.inputs, inside)
	if len(rows) == 0 {
		return r.rows, nil
	}
	found := append(slices.Clone(rows), also...)
	among := func(names []string) []string {
		return slices.DeleteFunc(slices.Clone(r.rows), func(name string) bool { return !slices.Contains(names, name) })
	}
	// A new take of a layer has its inputs, also when another one was louder.
	// Somebody who sings along this time is in it, unless a key said which inputs
	// the layer has.
	if mine := among(found); !r.fresh && len(mine) > 0 && (r.chosen || len(among(rows)) == 0) {
		rows = mine
	}
	return rows, slices.DeleteFunc(found, func(name string) bool { return slices.Contains(rows, name) })
}

// tracks returns the inputs of a take with these rows. A layer whose input isn't
// in the Studio any more keeps its own, and somebody who plays while nobody
// measures gets the first input.
func (r *run) tracks(f facts, rows []string) []string {
	if len(r.inputs) > 0 && slices.Equal(rows, r.rows) {
		return r.inputs
	}
	if tracks := f.tracksOfRows(rows); len(tracks) > 0 {
		return tracks
	}
	for _, row := range f.inputs {
		if !row.backing {
			return row.names()
		}
	}
	return nil
}

// write puts the take into the song as soon as somebody played and its place is
// known, and again after each break of a clock and with each other input. A program
// that dies then loses nothing.
func (p *pages) write(f facts, r *run) {
	if r.measured && !r.heard() {
		return
	}
	kept, _, ok := p.keep(f, r, r.where, false)
	if ok && (len(kept.takes) > len(r.ids) || !slices.Equal(kept.takes[0].Inputs, r.wrote)) {
		p.keepTakes(r, kept)
	}
}

func (p *pages) keepTakes(r *run, kept keptTake) {
	kept.again, kept.named = len(r.ids) > 0, r.named
	r.ids, r.wrote, r.named = nil, kept.takes[0].Inputs, kept.layer.Name
	for _, take := range kept.takes {
		r.ids = append(r.ids, take.ID)
	}
	p.song.editTake(kept.edit)
}

// finish ends a take at a place. A take that nobody played isn't one.
func (p *pages) finish(f facts, end int64) {
	s := p.song
	r := s.run
	r.end = end
	kept, heard, ok := p.keep(f, r, end, true)
	s.run = nil
	if !ok {
		s.lit = r.lit
		delete(s.joined, r.layer)
		if r.inside {
			p.note = "nothing was heard, no take"
		}
		return
	}
	p.keepTakes(r, kept)
	s.last, s.lit = r, r.layer
	delete(s.undo, r.layer)
	for _, id := range r.ids {
		s.halves[id] = r.ids
		s.played[id] = heard
		s.notes[id] = slices.DeleteFunc(slices.Clone(r.notes), func(n playedNote) bool { return !slices.Contains(kept.takes[0].Inputs, n.track) })
	}
	_, measured := f.late()
	switch {
	case !r.placing.sure() || !r.placing.compared():
		p.complain(f, "This take may be slightly out of time")
	case !measured && !p.saidLate:
		p.saidLate = true
		p.complain(f, "Layers may be slightly out of time until you measure the round trip")
	}
}

// keep returns an attempt as its takes, what somebody played, and false
// when there is nothing to keep. done is false while somebody still plays.
func (p *pages) keep(f facts, r *run, end int64, done bool) (keptTake, heardRows, bool) {
	s := p.song
	rate := s.base.Spec.SampleRate
	stopped := end <= r.at
	heard := r.tallyOf(!stopped)
	rows, also := r.played(f, !stopped)
	tracks := r.tracks(f, rows)
	begin := r.at
	early, before := r.lead.began(tracks, min(r.at, end), rate, r.at == 0 || stopped)
	if before {
		begin = early
	}
	if len(tracks) == 0 || stopped && !before || !stopped && r.measured && !r.sounded(heard) {
		return keptTake{}, heardRows{}, false
	}
	if done && r.measured {
		last := begin
		for _, track := range tracks {
			last = max(last, heard.of(track).last+framesIn(decay, rate))
		}
		if last > begin {
			end = min(end, last)
		}
	}
	song := s.view()
	kept := keptTake{layer: recording.Layer{ID: r.layer, Soloed: r.soloed}, fresh: r.fresh, takes: r.takes(f, song, tracks, begin, end, done)}
	if len(kept.takes) == 0 {
		return keptTake{}, heardRows{}, false
	}
	kept.layer.Name = layerName(song, f.inputOf(tracks), r.layer)
	kept.layer.Take = kept.takes[len(kept.takes)-1].ID
	if r.first {
		if r.counted || r.clicked {
			kept.grid = &recording.Grid{BeatsPerMinute: song.Spec.Click.BeatsPerMinute}
		} else {
			kept.noTempo = done
		}
	}
	return kept, heardRows{rows, also}, true
}

// takes returns the stretches of the files as takes, each one over the one
// before it.
func (r *run) takes(f facts, song *recording.Song, tracks []string, begin, end int64, done bool) []recording.Take {
	parts := r.placing.stretches(begin, end)
	if len(parts) == 0 && len(r.placing.clocks) > 0 {
		// The two programs have no clock in common. A take that is a little late is
		// better than none, also when the player is gone since.
		where := r.placing
		if f.player != nil && f.player.Run == r.id {
			if anchor, known := anchorByTime(*f.player, where.clocks[len(where.clocks)-1], where.fileRate); known {
				r.placing.guess = &anchor
			}
		}
		if r.placing.guess != nil {
			where.anchors = []playerAnchor{*r.placing.guess}
			parts = where.stretches(begin, end)
		}
	}
	var out []recording.Take
	ids, over := takeIDs(song.Spec), r.base
	for index, part := range parts {
		id := newID("t", ids)
		if index < len(r.ids) {
			id = r.ids[index]
		}
		ids = append(ids, id)
		out = append(out, recording.Take{
			ID: id, Number: r.number + index, Layer: r.layer, Inputs: slices.Clone(tracks), Recording: r.room,
			From: part.from, Frames: new(part.frames), At: part.at, Over: over,
		})
		over = id
	}
	if len(out) > 0 && !done {
		out[len(out)-1].Frames = nil
	}
	return out
}

// refine puts the last take at the place that the player knows after its end. It
// compared the clocks for longer then. A new load can come before control saw the
// end, and the state is another one than stopped then.
func (s *openedSong) refine(f facts) {
	r := s.last
	if r == nil || r.alone || f.player == nil || f.player.Run != r.id || plays(f.player) {
		return
	}
	s.last = nil
	r.placing.anchors = f.player.Anchors
	song := s.view()
	first, last := song.Take(r.ids[0]), song.Take(r.ids[len(r.ids)-1])
	if first == nil || last == nil || last.Frames == nil {
		return
	}
	parts := r.placing.stretches(first.At, last.At+*last.Frames*r.placing.songRate/max(r.placing.fileRate, 1))
	if len(parts) != len(r.ids) || parts[0].from == first.From && parts[len(parts)-1].at == last.At {
		return
	}
	for index, part := range parts {
		s.editTake(setTake(r.ids[index], func(t *recording.Take) { t.From, t.Frames, t.At = part.from, &part.frames, part.at }))
	}
}
