package studio

import (
	"cmp"
	"slices"
)

// ConditionBackingTracksReady is the condition of a Studio that has
// backing tracks. It is separate from ConditionReady, because a missing
// return must not stop a recording.
const ConditionBackingTracksReady = "BackingTracksReady"

// DefaultSinkClass is the DeviceClass of a playback device when a return
// names none. The guides of audio-operator create it.
const DefaultSinkClass = "audio-sink"

// BackingTrack is a song that people play along to, such as the one from
// a phone, and the channels of the Studio that it arrives on.
type BackingTrack struct {
	Name string `json:"name"`

	// Channels has one or two names of channels, with the left one first. It is
	// empty for a track that only a program plays.
	Channels []string `json:"channels,omitempty"`

	// Returns is where a program can send the song back to the interface.
	Returns *BackingReturns `json:"returns,omitempty"`
}

// BackingReturns are channels of an interface's playback side. Nothing is
// plugged in there, so they are numbers and not names. There are as many
// as the track has channels, if it has any, which the CRD's CEL rule enforces.
type BackingReturns struct {
	Mixer    string `json:"mixer"`
	Channels []int  `json:"channels"`
	Class    string `json:"class,omitempty"`
}

// ClassName returns the DeviceClass of the Sink. The CRD fills in the
// default, and an object from before that has none.
func (r BackingReturns) ClassName() string { return cmp.Or(r.Class, DefaultSinkClass) }

// BackingTrackStatus is what the operator found for one entry of
// spec.backingTracks.
type BackingTrackStatus struct {
	Name string `json:"name"`

	// Channels is in the order of the spec. It is empty when a name in it
	// isn't a channel, and when the spec has none.
	Channels []BackingChannel `json:"channels,omitempty"`

	// Returns is nil when the spec has none.
	Returns *BackingReturnsStatus `json:"returns,omitempty"`
}

// BackingChannel is one channel of a backing track. Source is the name of
// the channel's entry of spec.sources.
type BackingChannel struct {
	Channel string `json:"channel"`
	Number  int    `json:"number"`
	Source  string `json:"source"`
}

// BackingReturnsStatus is the Sink of a track's returns. Sink, Node, and
// Selector are empty until the operator finds exactly one Sink.
type BackingReturnsStatus struct {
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

// BackingChannelNames returns the channels of every backing track, each
// once. It reads only the spec, so it has them also while a track is
// missing its return.
func (s StudioSpec) BackingChannelNames() []string {
	var names []string
	for _, track := range s.BackingTracks {
		for _, channel := range track.Channels {
			if !slices.Contains(names, channel) {
				names = append(names, channel)
			}
		}
	}
	return names
}

// BackingChannels returns the channels of a backing track in the order of
// the track, because the left one is first. A track that only a program plays
// has none, and that is no error. The error is an
// *UnknownNameError for a name that isn't a channel. A group isn't one.
func (w *Wiring) BackingChannels(track BackingTrack) ([]BackingChannel, error) {
	var out []BackingChannel
	for _, name := range track.Channels {
		at := slices.IndexFunc(w.channels, func(c WiredChannel) bool { return c.Name == name })
		if at < 0 {
			return nil, &UnknownNameError{List: listChannels, Name: name}
		}
		out = append(out, BackingChannel{Channel: name, Number: w.channels[at].Number, Source: w.channels[at].Source})
	}
	return out, nil
}

// CurrentBackingTracks returns the backing tracks of the status, when the
// operator has seen the current spec. It returns them also while
// BackingTracksReady is False, because one missing return leaves the
// others usable. A return that wasn't found has no Sink. The error is a
// *NotReadyError.
func (s *Studio) CurrentBackingTracks() ([]BackingTrackStatus, error) {
	if len(s.Spec.BackingTracks) == 0 {
		return nil, nil
	}
	if err := s.seen(ConditionBackingTracksReady); err != nil {
		return nil, err
	}
	return s.Status.BackingTracks, nil
}
