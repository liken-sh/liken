package recording

import (
	"cmp"
	"slices"
)

// TakeChords are the chords of one take. A take in which nobody played a chord has an entry
// without any, so nobody looks for them again.
type TakeChords struct {
	Take string `json:"take"`
	// Inputs are the tracks that the chord finder heard, as one sound.
	Inputs []string    `json:"inputs"`
	Chords []TakeChord `json:"chords,omitempty"`
}

// TakeChord is a chord with its place in the files of the Recording, as Take.From counts it.
type TakeChord struct {
	// Name is empty where something sounds whose name isn't sure.
	Name   string `json:"name,omitempty"`
	From   int64  `json:"from"`
	Frames int64  `json:"frames"`
}

// SongChord is a chord with its place in the song. End is the frame after the last one.
type SongChord struct {
	Name    string
	At, End int64
}

// joined is how close two parts of a chord are, in seconds, when they are one. One take that
// goes on where another one ends can cut a chord in two.
const joined = 0.3

// ChordsOf returns the entry of a take, or nil. When somebody gave the take another input, the
// chords of the one before aren't its own any more.
func (s *Song) ChordsOf(take *Take) *TakeChords {
	at := slices.IndexFunc(s.Status.Chords, func(c TakeChords) bool { return c.Take == take.ID })
	if at < 0 {
		return nil
	}
	found := &s.Status.Chords[at]
	if slices.ContainsFunc(found.Inputs, func(name string) bool { return !slices.Contains(take.Inputs, name) }) {
		return nil
	}
	return found
}

// Chords returns the chords of the song and the layer that they come from: the first kept one
// that plays a chord with a name. A muted layer counts, because the song doesn't change with a
// mute. counts says whether the chords of these tracks may be there at all.
//
// awaited says whether somebody is about to find the chords of a take. There are no chords while
// the first layer waits for its own, so the ones of the next layer don't show for a moment.
func (s *Song) Chords(counts func(tracks []string) bool, awaited func(*Take) bool) (Layer, []SongChord) {
	for _, layer := range s.Spec.KeptLayers() {
		if chords := s.chordsIn(layer, counts); slices.ContainsFunc(chords, func(c SongChord) bool { return c.Name != "" }) {
			return layer, chords
		}
		if slices.ContainsFunc(s.Pieces(layer), func(p Piece) bool { return !p.Open && counts(p.Take.Inputs) && awaited(p.Take) }) {
			break
		}
	}
	return Layer{}, nil
}

func (s *Song) chordsIn(layer Layer, counts func(tracks []string) bool) []SongChord {
	var chords []SongChord
	add := func(next SongChord) {
		if last := len(chords) - 1; last >= 0 && chords[last].Name == next.Name && float64(next.At-chords[last].End) < joined*float64(s.Spec.SampleRate) {
			chords[last].End = next.End
			return
		}
		chords = append(chords, next)
	}
	for _, piece := range s.Pieces(layer) {
		if piece.Open {
			continue
		}
		found := s.ChordsOf(piece.Take)
		if heard := cmp.Or(found, &TakeChords{Inputs: piece.Take.Inputs}); !counts(heard.Inputs) {
			continue
		}
		if found == nil {
			// Nobody has heard this take yet.
			add(SongChord{At: piece.At, End: piece.End})
			continue
		}
		for _, chord := range found.Chords {
			from, to := max(chord.From, piece.From), min(chord.From+chord.Frames, piece.From+piece.Frames)
			if from < to {
				add(SongChord{chord.Name, piece.At + s.inSong(piece.Take, from-piece.From), piece.At + s.inSong(piece.Take, to-piece.From)})
			}
		}
	}
	return chords
}
