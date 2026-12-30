package main

// The keys of a song. Each one changes the song, moves through it, or begins and
// ends what runs.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// songActions has only the keys that help now: few of them in a take, and none that
// could lose it.
func (p *pages) songActions(f facts) map[string]action {
	s := p.song
	if p.field != nil {
		return map[string]action{}
	}
	actions := map[string]action{"/": p.toggleHelp}
	switch {
	case !s.begins.IsZero():
		actions["space"] = p.space
	case s.pending != nil:
		actions["space"] = p.space
		p.soundActions(f, actions)
	case p.deaf(f):
		actions["esc"] = p.escape
	case s.taking():
		actions["space"] = p.space
		actions["backspace"] = func(f facts, _ keyPress) { p.startOver(f) }
		p.lightActions(actions)
		p.soundActions(f, actions)
	default:
		actions["esc"] = p.escape
		p.lightActions(actions)
		p.soundActions(f, actions)
		p.tempoActions(actions)
		p.placeActions(actions)
		p.takeActions(f, actions)
		p.deleteAction(actions)
		p.nameLayerAction(f, actions)
		if s.run != nil || s.session == nil && p.canRecord(f) {
			actions["space"] = p.space
		}
		if s.run != nil || f.player != nil && canListen(s.heardSong()) {
			actions["enter"] = func(f facts, _ keyPress) {
				if s.run != nil {
					p.stopRun(f)
					return
				}
				p.listen(f, s.place)
			}
		}
	}
	if p.help {
		actions["esc"] = p.toggleHelp
	}
	return actions
}

// deaf reports whether the player can't play. Then only a take that already runs
// goes on.
func (p *pages) deaf(f facts) bool {
	return f.player != nil && f.player.State == playerFailed && !p.song.taking() || f.player == nil && f.noPlayer != "" && !p.song.taking()
}

// canListen reports whether a song has anything to hear. A new song has its
// click.
func canListen(song *recording.Song) bool {
	if len(song.Spec.Layers) == 0 {
		return song.Spec.Click != nil && !song.Spec.Click.Muted
	}
	return song.Length() > 0
}

func (p *pages) space(f facts, _ keyPress) {
	if f.now.Before(p.deafUntil) {
		return
	}
	p.deafUntil = f.now.Add(twicePressed)
	switch {
	case !p.song.begins.IsZero():
		p.song.begins = time.Time{}
	case p.song.pending != nil:
		p.cancel()
	case p.song.run != nil:
		p.stopRun(f)
	default:
		p.record(f, "")
	}
}

// escape stops saving the room first, and closes the song after that.
func (p *pages) escape(f facts, _ keyPress) {
	s := p.song
	if s.run != nil {
		p.stopRun(f)
	}
	if p.savesRoom(f) {
		held := f.room.shown.Metadata
		p.ended = held.UID
		s.asked = time.Time{}
		p.do(stopRecording{Name: held.Name, UID: held.UID})
		return
	}
	if !s.asked.IsZero() && f.room.shown == nil || f.room.shown != nil && f.room.shown.Metadata.Name != s.askedName {
		p.unwanted = s.askedName
	}
	p.closeSong(f)
}

// closeSong leaves the song. What isn't written yet still will be.
func (p *pages) closeSong(f facts) {
	if p.song.run != nil {
		p.stopRun(f)
	}
	p.do(unloadPlayer{})
	if p.song.session == nil {
		p.leaving = append(p.leaving, p.song)
	}
	p.song, p.open = nil, pageMain
}

// savesRoom reports whether the room is being saved for this song, and nobody
// ended that.
func (p *pages) savesRoom(f facts) bool {
	return f.room.keepsFor(p.song.name) && f.room.shown.Metadata.UID != p.ended
}

// lightActions moves the lit row through the click, the layers, and the row of a
// new take.
func (p *pages) lightActions(actions map[string]action) {
	s := p.song
	rows := []string{litClick}
	for _, layer := range s.shownLayers() {
		rows = append(rows, layer.ID)
	}
	if s.taking() && s.run.fresh {
		rows = append(rows, litNew)
	}
	if len(rows) < 2 {
		return
	}
	// A layer that somebody just deleted has its row until this key.
	at := max(0, slices.Index(rows, s.lit))
	light := func(by int) action {
		next := rows[min(max(at+by, 0), len(rows)-1)]
		return func(facts, keyPress) {
			if held := layerIn(s.view(), next); held == nil || !held.Deleted {
				s.lit = next
			}
		}
	}
	actions["up"], actions["down"] = light(-1), light(1)
}

// newRow returns the input that somebody plays into a new layer, or nil.
func (p *pages) newRow(f facts) []inputRow {
	names := []string{p.heard}
	if r := p.song.playing(); r != nil {
		names, _ = r.played(f, r.inside)
	}
	var rows []inputRow
	for _, name := range names {
		if row := f.row(name); row != nil {
			rows = append(rows, *row)
		}
	}
	return rows
}

// playing returns the take that runs or waits.
func (s *openedSong) playing() *run {
	if s.pending != nil {
		return s.pending
	}
	if s.taking() {
		return s.run
	}
	return nil
}

func (r *run) tallyOf(inside bool) tally {
	if inside {
		return r.tally
	}
	return r.early
}

// soundActions are the mutes, the solos, and the click. The row of a new layer
// has no sound yet that could be muted, so its mute is the one of its input on
// the mixer.
func (p *pages) soundActions(f facts, actions map[string]action) {
	s := p.song
	song := s.heardSong()
	if shown := s.shownLayers(); len(shown) > 0 {
		actions["digit"] = func(f facts, k keyPress) {
			layer := shown[k.row()]
			s.edit(f, muteLayer(layer.ID, !layer.Muted))
		}
	}
	if song.Spec.Click != nil || s.playing() == nil {
		actions["c"] = p.pressClick
	}
	lit := layerIn(song, s.lit)
	switch {
	case s.lit == litClick && actions["c"] != nil:
		actions["m"] = p.pressClick
	case s.lit == litNew:
		if rows := p.newRow(f); len(rows) > 0 && !slices.ContainsFunc(rows, func(r inputRow) bool { return !r.mutable() }) {
			actions["m"] = func(f facts, _ keyPress) {
				for _, row := range rows {
					p.muteRow(f, row)
				}
			}
		}
		actions["s"] = func(facts, keyPress) {
			r := s.playing()
			if s.joined[r.layer] {
				delete(s.joined, r.layer)
				return
			}
			r.soloed = !r.soloed
		}
	case lit != nil && sounds(song, *lit):
		actions["m"] = func(f facts, _ keyPress) { s.edit(f, muteLayer(lit.ID, !lit.Muted)) }
		actions["s"] = func(f facts, _ keyPress) {
			if !lit.Soloed && s.joined[lit.ID] {
				delete(s.joined, lit.ID)
				return
			}
			s.edit(f, soloLayer(lit.ID, !lit.Soloed))
		}
	}
}
