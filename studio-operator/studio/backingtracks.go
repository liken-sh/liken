package studio

import "slices"

// ConditionBackingTracksReady is the condition of a Studio that has
// backing tracks. It is separate from ConditionReady, because a fault in one
// must not stop a recording.
const ConditionBackingTracksReady = "BackingTracksReady"

// BackingTrack is a song that people play along to, such as the one from
// a phone, and the channels of the Studio that it arrives on.
type BackingTrack struct {
	Name string `json:"name"`

	// Channels has one or two names of channels, with the left one first.
	Channels []string `json:"channels"`

	// Playback is the name of an entry of StudioSpec.Playback, on which a
	// program can send the song back to the interface. It is empty for a
	// track that no program plays back.
	Playback string `json:"playback,omitempty"`
}

// BackingTrackStatus is what the operator found for one entry of
// spec.backingTracks.
type BackingTrackStatus struct {
	Name string `json:"name"`

	// Channels is in the order of the spec. It is empty when a name in it
	// isn't a channel.
	Channels []BackingChannel `json:"channels,omitempty"`
}

// BackingChannel is one channel of a backing track. Source is the name of
// the channel's entry of spec.sources.
type BackingChannel struct {
	Channel string `json:"channel"`
	Number  int    `json:"number"`
	Source  string `json:"source"`
}

// BackingChannelNames returns the channels of every backing track, each
// once. It reads only the spec, so it has them also while a track has a
// fault.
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
// the track, because the left one is first. The error is an *UnknownNameError
// for a name that isn't a channel. A group isn't one.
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
// BackingTracksReady is False, because a fault of one leaves the others
// usable. The error is a *NotReadyError.
func (s *Studio) CurrentBackingTracks() ([]BackingTrackStatus, error) {
	if len(s.Spec.BackingTracks) == 0 {
		return nil, nil
	}
	if err := s.seen(ConditionBackingTracksReady); err != nil {
		return nil, err
	}
	return s.Status.BackingTracks, nil
}
