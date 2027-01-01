package recording

// Pads lets the pads of a MIDI keyboard do what keys of the page do. ReadsPads
// reads it.
type Pads struct {
	// Port is a name in the Studio's playedFrom.
	Port string `json:"port"`
	// Channel is the MIDI channel on which the pads send, from 1.
	Channel int `json:"channel"`
	// Keys says which pad is which key. Without it, control has the
	// usual keys for them.
	Keys []PadKey `json:"keys,omitempty"`
	// Rows has the notes of the pads as they lie, for the picture on the page. Without
	// it, control has the usual rows.
	Rows [][]int `json:"rows,omitempty"`
}

// PadKey is one pad, by the number of its MIDI note, and the name of its key. Label is
// what is printed on the pad, and can be empty.
type PadKey struct {
	Note  int    `json:"note"`
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
}

// ReadsPads returns the pads, and nil when no pad does anything. They need a
// screen, because a pad does what a key of its page does.
func (s RecorderSpec) ReadsPads() *Pads {
	if s.Screen == nil {
		return nil
	}
	return s.Pads
}
