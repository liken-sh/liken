package recording

// Pads lets the pads of a MIDI keyboard do what keys of the page do. ReadsPads
// reads it.
type Pads struct {
	// Port is a name in the Studio's playedFrom.
	Port string `json:"port"`
	// Channel is the MIDI channel on which the pads send, from 1.
	Channel int `json:"channel"`
	// Keys says which pad is which key. Without it, the pads have usualPads.
	Keys []PadKey `json:"keys,omitempty"`
}

// PadKey is one pad, by the number of its MIDI note, and the name of its key. Label is
// what is printed on the pad, and can be empty.
type PadKey struct {
	Note  int    `json:"note"`
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
}

// usualPads are for 8 pads in two rows that send the notes from 36 on, from the
// lower left one, and have the numbers 1 to 8 on them in that order.
var usualPads = []PadKey{
	{40, "space", "5"}, {41, "enter", "6"}, {42, "backspace", "7"}, {43, "j", "8"},
	{36, "left", "1"}, {37, "right", "2"}, {38, "b", "3"}, {39, "]", "4"},
}

// Mapped returns the pads and their keys.
func (p Pads) Mapped() []PadKey {
	if len(p.Keys) == 0 {
		return usualPads
	}
	return p.Keys
}

// ReadsPads returns the pads, and nil when no pad does anything. They need a
// screen, because a pad does what a key of its page does.
func (s RecorderSpec) ReadsPads() *Pads {
	if s.Screen == nil {
		return nil
	}
	return s.Pads
}
