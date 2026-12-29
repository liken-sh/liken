package main

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// composeBackingTracks returns the status of spec.backingTracks and the
// condition BackingTracksReady. wiring is nil when it has a fault, and
// mixers has the status that this pass composed for each Mixer.
func composeBackingTracks(spec studio.StudioSpec, wiring *studio.Wiring, mixers map[string]*studio.Mixer) ([]studio.BackingTrackStatus, conditions.Condition) {
	var next []studio.BackingTrackStatus
	var problems []problem
	var found, warnings []string
	for _, track := range spec.BackingTracks {
		status, trouble := composeBackingTrack(track, spec.PlaybackNamed(track.Playback), wiring)
		next = append(next, status)
		if trouble != nil {
			named := *trouble
			named.message = track.Name + ": " + trouble.message
			problems = append(problems, named)
			continue
		}
		plays := "has no playback, so a program can't play it back"
		if track.Playback != "" {
			plays = "can come back on " + track.Playback
			warnings = append(warnings, silentTaps(status, mixers)...)
		}
		found = append(found, fmt.Sprintf("%s is on %s, and %s", track.Name, list(track.Channels), plays))
	}

	ready := conditions.Condition{Type: studio.ConditionBackingTracksReady, Status: conditions.False}
	switch {
	case wiring == nil:
		ready.Reason, ready.Message = reasonWiringInvalid, wiringInvalid
	case len(problems) > 0:
		ready.Status, ready.Reason, ready.Message = worst(problems)
	default:
		ready.Status, ready.Reason = conditions.True, reasonBackingTracksFound
		ready.Message = strings.Join(append(found, warnings...), ". ")
	}
	return next, ready
}

// composeBackingTrack returns the status of one track, and the reason why
// a program can't use it. playback is nil for a track without one.
func composeBackingTrack(wanted studio.BackingTrack, playback *studio.Playback, wiring *studio.Wiring) (studio.BackingTrackStatus, *problem) {
	next := studio.BackingTrackStatus{Name: wanted.Name}
	if wiring == nil {
		return next, nil
	}
	channels, err := wiring.BackingChannels(wanted)
	if err != nil {
		return next, failed(reasonChannelNotFound, "%v", err)
	}
	next.Channels = channels
	if playback == nil {
		return next, nil
	}
	// A program takes the song from the same card that it sends it back
	// on, so both are on the Mixer.
	for _, channel := range channels {
		if channel.Source != playback.Mixer {
			return next, failed(reasonChannelsNotOnMixer,
				"The channel %q is on %q, and the playback %q is on the Mixer %q. A program takes the song from the interface that it sends it back to",
				channel.Channel, channel.Source, playback.Name, playback.Mixer)
		}
	}
	return next, nil
}

// silentTaps warns about a mute that also silences what a program captures. A
// person can want it, so it isn't a fault.
func silentTaps(track studio.BackingTrackStatus, mixers map[string]*studio.Mixer) []string {
	var silenced []string
	for _, channel := range track.Channels {
		mixer, exists := mixers[channel.Source]
		if !exists {
			continue
		}
		if muted := mixer.Status.Muted(channel.Number); muted != nil && *muted && mixer.Status.Capture(channel.Number).FollowsMute() {
			silenced = append(silenced, channel.Channel)
		}
	}
	if len(silenced) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("At its USB tap, the mute of %s also silences what a program captures, so move the tap before the mute", list(silenced))}
}
