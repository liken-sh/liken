package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// composeBackingTracks returns the status of spec.backingTracks and the
// condition BackingTracksReady. wiring is nil when it has a fault, and
// mixers has the status that this pass composed for each Mixer.
func composeBackingTracks(ctx context.Context, wanted []studio.BackingTrack, wiring *studio.Wiring, mixers map[string]*studio.Mixer, find *finder) ([]studio.BackingTrackStatus, conditions.Condition) {
	var next []studio.BackingTrackStatus
	var problems []problem
	var found, warnings []string
	for _, track := range wanted {
		status, trouble := composeBackingTrack(ctx, track, wiring, mixers, find)
		next = append(next, status)
		if trouble != nil {
			named := *trouble
			named.message = track.Name + ": " + trouble.message
			problems = append(problems, named)
			continue
		}
		found = append(found, describeTrack(status))
		if status.Returns != nil {
			warnings = append(warnings, mixerWarnings(status, mixers[track.Returns.Mixer])...)
		}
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
// a program can't use it.
func composeBackingTrack(ctx context.Context, wanted studio.BackingTrack, wiring *studio.Wiring, mixers map[string]*studio.Mixer, find *finder) (studio.BackingTrackStatus, *problem) {
	next := studio.BackingTrackStatus{Name: wanted.Name}
	if wanted.Returns != nil {
		next.Returns = &studio.BackingReturnsStatus{Class: wanted.Returns.ClassName(), Channels: wanted.Returns.Channels}
	}
	if wiring == nil {
		return next, nil
	}
	channels, err := wiring.BackingChannels(wanted)
	if err != nil {
		return next, failed(reasonChannelNotFound, "%v", err)
	}
	next.Channels = channels
	if wanted.Returns == nil {
		return next, nil
	}
	mixer, exists := mixers[wanted.Returns.Mixer]
	if !exists {
		return next, failed(reasonMixerNotFound, "The Mixer %q doesn't exist", wanted.Returns.Mixer)
	}
	// A program takes the song from the same card that it sends it back
	// on, so both are on the Mixer.
	for _, channel := range channels {
		if channel.Source != mixer.Metadata.Name {
			return next, failed(reasonChannelsNotOnMixer,
				"The channel %q is on %q, and the returns are on the Mixer %q. A program takes the song from the interface that it sends it back to",
				channel.Channel, channel.Source, mixer.Metadata.Name)
		}
	}
	sink := find.findSink(ctx, mixer.Spec.Source, next.Returns.Class)
	next.Returns.Sink, next.Returns.Node, next.Returns.Selector = sink.name, sink.node, sink.selector
	return next, sink.problem
}

func describeTrack(track studio.BackingTrackStatus) string {
	if track.Returns == nil {
		return track.Name + " has no return, so a program can't play it back"
	}
	plays := "comes back"
	if len(track.Channels) == 0 {
		plays = "can play"
	}
	return fmt.Sprintf("%s %s on the channels %s of the Sink %q on the node %q",
		track.Name, plays, numbers(track.Returns.Channels), track.Returns.Sink, track.Returns.Node)
}

func numbers(channels []int) string {
	var out []string
	for _, channel := range channels {
		out = append(out, strconv.Itoa(channel))
	}
	return strings.Join(out, ", ")
}

// mixerWarnings returns a sentence for each setting of the mixer that
// decides what a player hears. A person makes these settings, and can
// want any of them, so they are not faults.
func mixerWarnings(track studio.BackingTrackStatus, mixer *studio.Mixer) []string {
	var warnings []string
	for _, channel := range track.Returns.Channels {
		if warning := returnWarning(mixer, channel); warning != "" {
			warnings = append(warnings, warning)
		}
	}
	var open, silenced []string
	for _, channel := range track.Channels {
		muted := mixer.Status.Muted(channel.Number)
		switch {
		case muted == nil:
		case !*muted:
			open = append(open, channel.Channel)
		case mixer.Status.Capture(channel.Number).FollowsMute():
			silenced = append(silenced, channel.Channel)
		}
	}
	if len(open) > 0 {
		warnings = append(warnings, fmt.Sprintf("The mixer doesn't mute %s, so the song is heard twice, some seconds apart", list(open)))
	}
	if len(silenced) > 0 {
		warnings = append(warnings, fmt.Sprintf("At its USB tap, the mute of %s also silences what a program captures, so move the tap before the mute", list(silenced)))
	}
	return warnings
}

// returnWarning says that nobody hears one return channel, when no input
// of the mixer takes its sound from it. The input of the same number is
// the one that a person usually switches.
func returnWarning(mixer *studio.Mixer, channel int) string {
	inputs := mixer.Status.Inputs
	if slices.ContainsFunc(inputs, func(i studio.MixerInput) bool { return i.FromUSB == channel }) {
		return ""
	}
	at := slices.IndexFunc(inputs, func(i studio.MixerInput) bool { return i.Number == channel })
	if at < 0 {
		return ""
	}
	state := "doesn't take its sound from USB"
	if other := inputs[at].FromUSB; other != 0 {
		state = fmt.Sprintf("takes the USB channel %d", other)
	}
	return fmt.Sprintf("Nobody hears what a program plays on the return channel %d, because input %d of the Mixer %q %s",
		channel, channel, mixer.Metadata.Name, state)
}
