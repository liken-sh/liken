package main

// A layer that somebody deletes. The Song keeps it with its takes
// (recording.Layer.Deleted), and the page keeps its row until the next key, so the
// same key brings it back.

import (
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// removedLayer is a layer that the key delete hid. place is where the next take
// began before that.
type removedLayer struct {
	id    string
	place int64
}

// deleteAction deletes the lit layer, or brings back the one that is still there.
func (p *pages) deleteAction(actions map[string]action) {
	s := p.song
	if s.removed != nil {
		actions["delete"] = func(f facts, _ keyPress) {
			gone := *s.removed
			s.removed, s.returning = nil, &gone
			s.edit(f, deleteLayer(gone.id, false))
			if s.run == nil {
				s.place = gone.place
			}
		}
		return
	}
	lit := layerIn(s.heardSong(), s.lit)
	if lit == nil {
		return
	}
	actions["delete"] = func(f facts, _ keyPress) {
		s.removed, s.returning = &removedLayer{lit.ID, s.place}, nil
		s.edit(f, deleteLayer(lit.ID, true))
		s.place = min(s.place, s.view().Length())
	}
}

// shownLayers returns the layers that have a row: those of heardSong, and the one
// that somebody just deleted in its old place.
func (s *openedSong) shownLayers() []recording.Layer {
	if s.removed == nil {
		return s.heardSong().Spec.Layers
	}
	return slices.DeleteFunc(s.view().Spec.Layers, func(l recording.Layer) bool { return l.Deleted && l.ID != s.removed.id })
}

// forgetRemoved takes the row of the deleted layer away, and lights the layer that
// is there now, or the last one.
func (s *openedSong) forgetRemoved() {
	if s.removed == nil {
		return
	}
	s.lit = s.besides(s.removed.id)
	s.removed = nil
}

// besides returns the row that a layer leaves to somebody who had it lit.
func (s *openedSong) besides(id string) string {
	lit, passed := litClick, false
	for _, layer := range s.view().Spec.Layers {
		passed = passed || layer.ID == id
		if !layer.Deleted {
			lit = layer.ID
			if passed {
				return lit
			}
		}
	}
	return lit
}

// settleRows follows a layer that kubectl deleted or brought back. before is the
// song as the page had it until now.
func (s *openedSong) settleRows(before *recording.Song) {
	now := s.heardSong()
	s.checkReturning(now)
	if s.removed != nil && layerIn(now, s.removed.id) != nil {
		// Also after a write that the API server refused.
		if s.run == nil {
			s.place = min(s.removed.place, now.Length())
		}
		s.removed = nil
	}
	if len(now.Spec.Layers) < len(before.Spec.Layers) && s.run == nil {
		s.place = min(s.place, now.Length())
	}
	if held := layerIn(s.view(), s.lit); held != nil && layerIn(now, s.lit) == nil && s.removed == nil && s.playing() == nil {
		s.lit = s.besides(s.lit)
	}
}

// checkReturning shows the row of a deleted layer again when the API server didn't
// bring the layer back. Otherwise somebody who tries again deletes the next one.
func (s *openedSong) checkReturning(now *recording.Song) {
	gone := s.returning
	switch {
	case gone == nil:
	case layerIn(now, gone.id) == nil:
		s.returning = nil
		if s.lit == gone.id && layerIn(s.view(), gone.id) != nil {
			s.removed = gone
		}
	case len(s.waiting) == 0:
		s.returning = nil
	}
}
