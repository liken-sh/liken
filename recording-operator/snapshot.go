package main

// Arming a Recording. The operator resolves the names of its spec against
// the Studio once, and copies the result into the status before it
// creates anything. A person can then edit the Studio for the next
// session while this one runs.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// waiting is why a session isn't capturing: the reason and the message of
// the condition.
type waiting struct{ reason, message string }

// cluster is what a pass reads from the watches of the kinds that other
// people and operators write.
type cluster struct {
	recordings []recording.Recording
	studios    map[string]studio.Studio
	sources    map[string]audioSource
	// synthesizers is empty while midi-operator isn't installed.
	synthesizers map[string]synthesizer
	// recorders are only for the song that a session plays along to.
	recorders map[string]*recording.Recorder
	// studioKindMissing is true when the cluster has no Studio kind.
	studioKindMissing bool
}

// zone returns the location that a Recording's times are written in. The
// empty name is UTC. LoadLocation accepts Local, which would be the time
// zone of the operator's container, so it is refused.
func zone(name string) (*time.Location, error) {
	if strings.EqualFold(name, "local") {
		return nil, errors.New("Local isn't the name of a time zone")
	}
	return time.LoadLocation(name)
}

// takeSnapshot resolves the session's wiring, or returns what the session
// waits for.
func (c *cluster) takeSnapshot(r *recording.Recording) (*recording.Snapshot, *waiting) {
	if _, err := zone(r.Spec.TimeZone); err != nil {
		return nil, &waiting{reasonTimeZoneUnknown, fmt.Sprintf("spec.timeZone is %q, which isn't an IANA time zone such as America/New_York, and it can't change: create a new Recording", r.Spec.TimeZone)}
	}
	from, tracks, why := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if why != nil {
		return nil, why
	}
	entry := tracks[0].Source
	resolved, err := from.ReadySource(entry)
	if err != nil {
		return nil, &waiting{reasonStudioNotReady, sentence(err.Error())}
	}
	source, found := c.sources[resolved.Source]
	if !found {
		return nil, &waiting{reasonSourceNotFound, fmt.Sprintf("The Studio %s uses the Source %s, which doesn't exist", r.Spec.Studio, resolved.Source)}
	}
	if altered := source.altered(); altered != nil {
		return nil, altered
	}
	taken := &recording.Snapshot{
		TakenAt: c.nextSnapshotTime(), Source: resolved.Source, Class: resolved.Class, Selector: resolved.Selector,
	}
	for _, track := range tracks {
		at := slices.IndexFunc(resolved.Channels, func(s studio.ChannelStatus) bool { return s.Name == track.Name })
		held := recording.Track{Number: track.Number, Name: track.Name}
		if at >= 0 {
			held.Tap = resolved.Channels[at].Tap
		}
		taken.Tracks = append(taken.Tracks, held)
	}
	taken.Instruments = c.instrumentsOf(from, tracks)
	wired := from.Spec.Sources[slices.IndexFunc(from.Spec.Sources, func(e studio.SourceEntry) bool { return e.EntryName() == entry })]
	taken.Mixer = wired.Mixer
	for _, channel := range wired.Channels {
		taken.Channels = append(taken.Channels, recording.Channel(channel))
	}
	for _, group := range from.Spec.Groups {
		taken.Groups = append(taken.Groups, recording.Group(group))
	}
	taken.Chords = chordInputsOf(&from, r.Spec.Chords, tracks)
	return taken, nil
}

// studioNamed returns a Studio, or why there is none.
func (c *cluster) studioNamed(namespace, name string) (studio.Studio, *waiting) {
	if c.studioKindMissing {
		return studio.Studio{}, &waiting{reasonStudioKindMissing, "The cluster has no Studio kind. Install studio-operator"}
	}
	from, found := c.studios[namespace+"/"+name]
	if !found {
		return studio.Studio{}, &waiting{reasonStudioNotFound, fmt.Sprintf("The namespace %s has no Studio named %s", namespace, name)}
	}
	return from, nil
}

// selectTracks returns a Studio and the channels that a session of it
// records, or why there can't be such a session. All of the channels are
// on one interface.
func (c *cluster) selectTracks(namespace, name string, channels recording.Channels) (studio.Studio, []studio.WiredChannel, *waiting) {
	from, unknown := c.studioNamed(namespace, name)
	if unknown != nil {
		return studio.Studio{}, nil, unknown
	}
	tracks, err := studio.Select(from.Spec, channels.Include, channels.Exclude)
	if err != nil {
		return studio.Studio{}, nil, unselected(err)
	}
	if other := slices.IndexFunc(tracks, func(t studio.WiredChannel) bool { return t.Source != tracks[0].Source }); other >= 0 {
		return studio.Studio{}, nil, &waiting{reasonSeveralSources, fmt.Sprintf("The channel %s is on %s and %s is on %s, and one Recording records from one interface. Select the channels of one, and create another Recording for the other",
			tracks[0].Name, tracks[0].Source, tracks[other].Name, tracks[other].Source)}
	}
	return from, tracks, nil
}

// unselected returns the reason for an error of studio.Select. A fault in
// the Studio's own names has the reason that the Studio's WiringValid
// condition has.
func unselected(err error) *waiting {
	reason := reasonNoChannels
	var wiring *studio.WiringError
	var unknown *studio.UnknownNameError
	switch {
	case errors.As(err, &wiring):
		reason = wiring.Reason
	case errors.As(err, &unknown):
		reason = reasonChannelNotFound
	}
	return &waiting{reason, sentence(err.Error())}
}

// sentence returns an error's text with a capital, as a condition's
// message starts.
func sentence(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// nextSnapshotTime returns the current time, or a moment after the latest
// snapshot when the clock is behind it. The snapshots' order decides who
// gets an interface, and another copy of the operator, on a machine whose
// clock is behind, could otherwise put a new Recording before one that is
// already recording.
func (c *cluster) nextSnapshotTime() time.Time {
	now := time.Now().UTC()
	for index := range c.recordings {
		if held := c.recordings[index].Status.Snapshot; held != nil && !now.After(held.TakenAt) {
			now = held.TakenAt.Add(time.Nanosecond)
		}
	}
	return now
}
