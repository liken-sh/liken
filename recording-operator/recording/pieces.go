package recording

import "math"

// Piece is a stretch of a Recording that a layer plays. The pieces of a layer
// follow one another in the song, and never overlap.
type Piece struct {
	Take *Take

	// From and Frames count the frames of the Recording's files.
	From   int64
	Frames int64

	// At and End are places in the song. End is the frame after the last one.
	At  int64
	End int64

	// Open means that nobody knows yet where the take ends, as while somebody
	// plays it. Frames and End are 0 then.
	Open bool
}

// Pieces returns what a layer plays, in the order of the song: its take, and
// before and after it the take that this one is over. That one can be over
// another in turn. A take with breaks gives several pieces, with silence between
// them. A take that is thrown away still counts there, because
// somebody chose the take that needs it.
func (s *Song) Pieces(layer Layer) []Piece {
	chosen := s.Take(layer.Take)
	if chosen == nil || chosen.ThrownAway {
		return nil
	}
	return s.pieces(chosen, math.MinInt64, math.MaxInt64, map[string]bool{})
}

// pieces returns what a take and the ones under it have between two places in
// the song. used has the takes above this one, so a circle in the spec ends.
func (s *Song) pieces(t *Take, low, high int64, used map[string]bool) []Piece {
	if t == nil || used[t.ID] || low >= high {
		return nil
	}
	used[t.ID] = true
	defer delete(used, t.ID)

	last, known := s.End(t)
	parts := t.stretches(last)
	end := int64(math.MaxInt64)
	if known {
		final := parts[len(parts)-1]
		end = final.At + s.inSong(t, last-final.From)
	}
	under := s.Take(t.Over)
	out := s.pieces(under, low, min(high, t.At), used)
	for index, part := range parts {
		until, fileEnd := end, last
		if index+1 < len(parts) {
			next := parts[index+1]
			until, fileEnd = min(part.At+s.inSong(t, next.From-part.From), next.At), next.From
		}
		from, to := max(low, part.At), min(high, until)
		if from >= to {
			continue
		}
		piece := Piece{Take: t, At: from, From: part.From + s.inFile(t, from-part.At)}
		if to == math.MaxInt64 {
			piece.Open = true
		} else {
			piece.End = to
			piece.Frames = min(part.From+s.inFile(t, to-part.At), fileEnd) - piece.From
		}
		out = append(out, piece)
	}
	return append(out, s.pieces(under, max(low, end), high, used)...)
}

// stretches returns where the sound of a take goes on without a break, up to the frame
// at which the take ends. It leaves out a break that isn't after the one before it, both
// in the files and in the song, because pieces must not overlap.
func (t *Take) stretches(last int64) []Break {
	parts := []Break{{From: t.From, At: t.At}}
	for _, next := range t.Breaks {
		if held := parts[len(parts)-1]; next.From > held.From && next.At > held.At && next.From < last {
			parts = append(parts, next)
		}
	}
	return parts
}

// End returns the frame of the Recording's files at which a take ends, and
// false while nobody knows it. A take without Frames ends where the next take
// of the same Recording begins, or with the Recording. A program that died in
// the middle of a take leaves one like that.
func (s *Song) End(t *Take) (int64, bool) {
	if t.Frames != nil {
		return t.From + *t.Frames, true
	}
	end, known := int64(math.MaxInt64), false
	for _, other := range s.Spec.Takes {
		if other.Recording.UID == t.Recording.UID && other.From > t.From {
			end, known = min(end, other.From), true
		}
	}
	if from := s.Recording(t.Recording.UID); from != nil && from.Frames > 0 {
		end, known = min(end, max(from.Frames, t.From)), true
	}
	return end, known
}

// Length returns the frame at which the last layer ends. A muted layer counts. A
// deleted one and a take that is still being played don't.
func (s *Song) Length() int64 {
	var length int64
	for _, layer := range s.Spec.KeptLayers() {
		for _, piece := range s.Pieces(layer) {
			length = max(length, piece.End)
		}
	}
	return length
}

// inSong converts a number of frames of a take's files to frames of the song,
// and inFile the other way. A Recording whose rate isn't known yet has the
// rate of the song.
func (s *Song) inSong(t *Take, frames int64) int64 {
	return convert(frames, s.rateOf(t), s.Spec.SampleRate)
}

func (s *Song) inFile(t *Take, frames int64) int64 {
	return convert(frames, s.Spec.SampleRate, s.rateOf(t))
}

func (s *Song) rateOf(t *Take) int64 {
	if from := s.Recording(t.Recording.UID); from != nil && from.SampleRate > 0 {
		return from.SampleRate
	}
	return s.Spec.SampleRate
}

// convert rounds to the nearest frame, and a half to the even one, as the
// player does.
func convert(frames, from, to int64) int64 {
	if from == to || from <= 0 {
		return frames
	}
	return int64(math.RoundToEven(float64(frames) * float64(to) / float64(from)))
}
