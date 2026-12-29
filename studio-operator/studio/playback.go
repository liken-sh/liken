package studio

import "cmp"

// ConditionPlaybackReady is the condition of a Studio that has playback
// channels. It is separate from ConditionReady, because a missing Sink must
// not stop a recording.
const ConditionPlaybackReady = "PlaybackReady"

// DefaultSinkClass is the DeviceClass of a playback device when an entry
// names none. The guides of audio-operator create it.
const DefaultSinkClass = "audio-sink"

// Playback names the channels of an interface that carry what a computer
// plays. Nothing is plugged in there, so they are numbers and not names.
type Playback struct {
	Name  string `json:"name"`
	Mixer string `json:"mixer"`

	// Channels has one or two numbers, with the left one first.
	Channels []int  `json:"channels"`
	Class    string `json:"class,omitempty"`
}

// ClassName returns the DeviceClass of the Sink. The CRD fills in the
// default, and an object from before that has none.
func (p Playback) ClassName() string { return cmp.Or(p.Class, DefaultSinkClass) }

// PlaybackStatus is the Sink behind one entry of spec.playback. Sink and Node
// are empty until the operator finds exactly one Sink. Selector is empty while
// no claim can have it, so a program decides by its own entry's Selector: the
// condition PlaybackReady is about all of them.
type PlaybackStatus struct {
	Name string `json:"name"`

	// Sink is the name of the audio.liken.sh Sink, and Node is the
	// machine that has it.
	Sink string `json:"sink,omitempty"`
	Node string `json:"node,omitempty"`

	// Class and Selector are what a ResourceClaim for the Sink has.
	Class    string `json:"class"`
	Selector string `json:"selector,omitempty"`

	// Channels has the numbers of the playback channels, the left first.
	Channels []int `json:"channels"`
}

// PlaybackNamed returns the entry of spec.playback with a name, or nil.
func (s StudioSpec) PlaybackNamed(name string) *Playback {
	for index := range s.Playback {
		if s.Playback[index].Name == name {
			return &s.Playback[index]
		}
	}
	return nil
}

// CurrentPlayback returns the playback channels of the status, when the
// operator has seen the current spec. It returns them also while
// PlaybackReady is False, because one missing Sink leaves the others usable.
// An entry whose Sink wasn't found has none. The error is a *NotReadyError.
func (s *Studio) CurrentPlayback() ([]PlaybackStatus, error) {
	if len(s.Spec.Playback) == 0 {
		return nil, nil
	}
	if err := s.seen(ConditionPlaybackReady); err != nil {
		return nil, err
	}
	return s.Status.Playback, nil
}
