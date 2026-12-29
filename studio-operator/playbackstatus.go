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

// composePlayback returns the status of spec.playback and the condition
// PlaybackReady. mixers has the status that this pass composed for each
// Mixer. The names of the wiring have no part in it, so a fault there doesn't
// silence a program that plays.
func composePlayback(ctx context.Context, wanted []studio.Playback, mixers map[string]*studio.Mixer, find *finder) ([]studio.PlaybackStatus, conditions.Condition) {
	var next []studio.PlaybackStatus
	var problems []problem
	var found, warnings []string
	for _, entry := range wanted {
		status, trouble := composePlaybackEntry(ctx, entry, mixers, find)
		next = append(next, status)
		if trouble != nil {
			named := *trouble
			named.message = entry.Name + ": " + trouble.message
			problems = append(problems, named)
			continue
		}
		found = append(found, fmt.Sprintf("%s plays on the channels %s of the Sink %q on the node %q", entry.Name, numbers(status.Channels), status.Sink, status.Node))
		warnings = append(warnings, silentChannels(entry, mixers[entry.Mixer])...)
	}
	ready := conditions.Condition{Type: studio.ConditionPlaybackReady, Status: conditions.True, Reason: reasonPlaybackFound}
	ready.Message = strings.Join(append(found, warnings...), ". ")
	if len(problems) > 0 {
		ready.Status, ready.Reason, ready.Message = worst(problems)
	}
	return next, ready
}

// composePlaybackEntry returns the status of one entry, and the reason why a
// program can't play on it.
func composePlaybackEntry(ctx context.Context, wanted studio.Playback, mixers map[string]*studio.Mixer, find *finder) (studio.PlaybackStatus, *problem) {
	next := studio.PlaybackStatus{Name: wanted.Name, Class: wanted.ClassName(), Channels: wanted.Channels}
	mixer, exists := mixers[wanted.Mixer]
	if !exists {
		return next, failed(reasonMixerNotFound, "The Mixer %q doesn't exist", wanted.Mixer)
	}
	sink := find.findSink(ctx, mixer.Spec.Source, next.Class)
	next.Sink, next.Node, next.Selector = sink.name, sink.node, sink.selector
	return next, sink.problem
}

func numbers(channels []int) string {
	var out []string
	for _, channel := range channels {
		out = append(out, strconv.Itoa(channel))
	}
	return strings.Join(out, ", ")
}

// silentChannels returns a sentence for each channel of an entry that nobody
// can hear at the mixer now. A person makes these settings, and can want any of
// them, so they are not faults.
func silentChannels(entry studio.Playback, mixer *studio.Mixer) []string {
	var warnings []string
	for _, channel := range entry.Channels {
		if why := whySilent(mixer, channel); why != "" {
			warnings = append(warnings, fmt.Sprintf("Nobody hears what a program plays on the channel %d of %s, because %s", channel, entry.Name, why))
		}
	}
	return warnings
}

// whySilent returns why nobody hears one playback channel, or an empty string.
// Any input of the mixer can take the channel. When none does, the input of the
// same number is the one that a person usually switches.
func whySilent(mixer *studio.Mixer, channel int) string {
	inputs := mixer.Status.Inputs
	var taking []string
	open := false
	for _, input := range mixer.Status.InputsFrom(channel) {
		taking = append(taking, strconv.Itoa(input.Number))
		// A mute that the mixer hasn't reported is no reason for a warning.
		open = open || input.Muted == nil || !*input.Muted
	}
	switch {
	case open:
		return ""
	case len(taking) == 1:
		return fmt.Sprintf("the Mixer %q mutes input %s, which takes it", mixer.Metadata.Name, taking[0])
	case len(taking) > 1:
		return fmt.Sprintf("the Mixer %q mutes the inputs %s, which take it", mixer.Metadata.Name, strings.Join(taking, ", "))
	}
	at := slices.IndexFunc(inputs, func(i studio.MixerInput) bool { return i.Number == channel })
	if at < 0 {
		return ""
	}
	state := "doesn't take its sound from USB"
	if other := inputs[at].FromUSB; other != 0 {
		state = fmt.Sprintf("takes the USB channel %d", other)
	}
	return fmt.Sprintf("input %d of the Mixer %q %s", channel, mixer.Metadata.Name, state)
}
