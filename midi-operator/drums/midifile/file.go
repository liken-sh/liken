// Package midifile reads and writes the notes of a Standard MIDI File that
// has one pattern: one tempo at its start, and one meter.
package midifile

// A File is one pattern. Its times are in ticks of the file.
type File struct {
	TicksPerQuarterNote   int
	QuarterNotesPerMinute float64
	Beats, Unit           int
	// Length is where the file ends, which can be after its last note.
	Length int
	// Notes are in the order of their start.
	Notes []Note
}

// A Note is one note, from its start to its end.
type Note struct {
	Start, Length          int
	Channel, Key, Velocity byte
}

// BarLength is the length of one bar, in ticks.
func (f File) BarLength() int {
	return f.TicksPerQuarterNote * 4 * f.Beats / f.Unit
}

// Bars is how many bars the pattern has. A program can put the end of its
// last note, and so the end of the file, a little after the last bar. So the
// end counts only when it's exactly at the end of a bar.
func (f File) Bars() int {
	bar := f.BarLength()
	bars := 0
	if f.Length%bar == 0 {
		bars = f.Length / bar
	}
	for _, note := range f.Notes {
		bars = max(bars, note.Start/bar+1)
	}
	return bars
}

const (
	headerChunk = "MThd"
	trackChunk  = "MTrk"

	metaEvent         = 0xFF
	metaEndOfTrack    = 0x2F
	metaTempo         = 0x51
	metaTimeSignature = 0x58

	microsecondsPerMinute = 60_000_000
)
