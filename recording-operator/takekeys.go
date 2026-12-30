package main

// The keys that change the take of a layer: another one, none, or another input.

import (
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// takeActions changes the take of the lit layer.
func (p *pages) takeActions(f facts, actions map[string]action) {
	s := p.song
	song := s.view()
	lit := layerIn(song, s.lit)
	if lit == nil || lit.Deleted {
		return
	}
	layer := *lit
	if s.run != nil || p.canRecord(f) && s.session == nil {
		actions["backspace"] = func(f facts, _ keyPress) {
			if s.run != nil {
				p.stopRun(f)
			}
			p.record(f, layer.ID)
		}
	}
	if next := nextTake(song, layer); next != "" {
		actions["t"] = func(f facts, _ keyPress) {
			delete(s.undo, layer.ID)
			s.edit(f, chooseTake(layer.ID, next))
		}
	}
	take := song.Take(layer.Take)
	if take == nil {
		return
	}
	actions["x"] = func(f facts, _ keyPress) { p.throwOrBringBack(f, song, layer, *take) }
	if other := p.otherInput(f, *take); len(other) > 0 {
		actions["i"] = func(f facts, _ keyPress) { p.changeInput(f, song, layer, *take, other) }
	}
}

// nextTake returns the take after the chosen one. The ones that are thrown away
// come last, and are silent.
func nextTake(song *recording.Song, layer recording.Layer) string {
	takes := takesOf(song, layer.ID)
	slices.SortStableFunc(takes, func(a, b recording.Take) int {
		switch {
		case a.ThrownAway == b.ThrownAway:
			return 0
		case a.ThrownAway:
			return 1
		}
		return -1
	})
	if len(takes) < 2 {
		return ""
	}
	at := slices.IndexFunc(takes, func(t recording.Take) bool { return t.ID == layer.Take })
	return takes[(at+1)%len(takes)].ID
}

// throwOrBringBack throws the chosen take away, and the layer plays the last one
// that is left. A second press brings back what the first one threw away.
func (p *pages) throwOrBringBack(f facts, song *recording.Song, layer recording.Layer, take recording.Take) {
	s := p.song
	if undone := s.undo[layer.ID]; undone != "" {
		delete(s.undo, layer.ID)
		s.edit(f, change([]songEdit{throwAway(undone, false), chooseTake(layer.ID, undone)}))
		return
	}
	if take.ThrownAway {
		s.edit(f, throwAway(take.ID, false))
		return
	}
	s.undo[layer.ID] = take.ID
	edits := []songEdit{throwAway(take.ID, true)}
	left := slices.DeleteFunc(takesOf(song, layer.ID), func(t recording.Take) bool { return t.ThrownAway || t.ID == take.ID })
	if len(left) > 0 {
		edits = append(edits, chooseTake(layer.ID, left[len(left)-1].ID))
	}
	s.edit(f, change(edits))
}

// otherInput returns the tracks that the key i gives a take: first the ones that it
// got at its end, then each input that somebody played in it, then all of those
// together, and then every other one. So the key can always reach the right one.
func (p *pages) otherInput(f facts, take recording.Take) []string {
	var options [][]string
	add := func(names []string) {
		tracks := f.tracksOfRows(names)
		if len(tracks) > 0 && !slices.ContainsFunc(options, func(held []string) bool { return sameSet(held, tracks) }) {
			options = append(options, tracks)
		}
	}
	heard := p.song.played[take.ID]
	played := heard.all()
	if len(played) > 0 {
		add(heard.take)
	}
	for _, name := range played {
		add([]string{name})
	}
	if len(played) > 1 {
		add(played)
	}
	for _, row := range f.inputs {
		if !row.backing {
			add([]string{row.name})
		}
	}
	at := slices.IndexFunc(options, func(held []string) bool { return sameSet(held, take.Inputs) })
	if len(options) == 0 || at >= 0 && len(options) == 1 {
		return nil
	}
	return options[(at+1)%len(options)]
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (p *pages) changeInput(f facts, song *recording.Song, layer recording.Layer, take recording.Take, tracks []string) {
	s := p.song
	s.chosen[layer.ID] = true
	halves := s.halves[take.ID]
	if len(halves) == 0 {
		halves = []string{take.ID}
	}
	var edits []songEdit
	for _, id := range halves {
		edits = append(edits, setTake(id, func(t *recording.Take) { t.Inputs = slices.Clone(tracks) }))
	}
	if namedAfter(layer.Name, f.inputOf(take.Inputs)) {
		name := layerName(song, f.inputOf(tracks), layer.ID)
		edits = append(edits, setLayer(layer.ID, func(l *recording.Layer) { l.Name = name }))
	}
	s.edit(f, change(edits))
}
