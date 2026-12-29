package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// composeStudioStatus returns the status of a Studio. mixers has the
// status that this pass composed for each Mixer. It returns the
// conditions apart from the status, and settle sets them.
func composeStudioStatus(ctx context.Context, spec studio.StudioSpec, mixers map[string]*studio.Mixer, find *finder) (studio.StudioStatus, []conditions.Condition) {
	var next studio.StudioStatus
	valid := conditions.Condition{Type: conditionWiringValid, Status: conditions.True, Reason: reasonNamesResolved, Message: "Every name is unique and every group resolves to channels"}
	wiring, err := studio.Resolve(spec)
	if err != nil {
		valid.Status, valid.Message = conditions.False, sentence(err.Error())
		var fault *studio.WiringError
		if errors.As(err, &fault) {
			valid.Reason = fault.Reason
		}
	} else {
		next.Groups = wiring.Groups()
	}

	var problems []problem
	for _, entry := range spec.Sources {
		source, trouble := composeSource(ctx, entry, mixers, find)
		next.Sources = append(next.Sources, source)
		if trouble != nil {
			named := *trouble
			named.message = fmt.Sprintf("%s: %s", source.Name, trouble.message)
			problems = append(problems, named)
		}
	}
	problems = append(repeatedSources(next.Sources), problems...)
	wanted := []conditions.Condition{valid, studioReady(err == nil, next.Sources, problems)}
	if len(spec.Instruments) > 0 {
		var ready conditions.Condition
		next.Instruments, ready = composeInstruments(ctx, spec.Instruments, wiring, next.Sources, find)
		wanted = append(wanted, ready)
	}
	if len(spec.Playback) > 0 {
		var ready conditions.Condition
		next.Playback, ready = composePlayback(ctx, spec.Playback, mixers, find)
		wanted = append(wanted, ready)
	}
	if len(spec.BackingTracks) > 0 {
		var ready conditions.Condition
		next.BackingTracks, ready = composeBackingTracks(spec, wiring, mixers)
		wanted = append(wanted, ready)
	}
	return next, wanted
}

// composeSource returns the status of one entry of spec.sources.
func composeSource(ctx context.Context, entry studio.SourceEntry, mixers map[string]*studio.Mixer, find *finder) (studio.SourceStatus, *problem) {
	source := studio.SourceStatus{Name: entry.EntryName()}
	want, reported := entry.Source, studio.MixerStatus{}
	if entry.Mixer != "" {
		want = nil
		if mixer, exists := mixers[entry.Mixer]; exists {
			want, reported = &mixer.Spec.Source, mixer.Status
		}
	}
	for _, channel := range entry.Channels {
		source.Channels = append(source.Channels, studio.ChannelStatus{
			Number: channel.Number, Name: channel.Name, Capture: reported.Capture(channel.Number),
		})
	}
	if want == nil {
		return source, failed(reasonMixerNotFound, "The Mixer %q doesn't exist", entry.Mixer)
	}
	found := find.find(ctx, *want)
	source.SelectedSource = found.SelectedSource
	return source, found.problem
}

// repeatedSources returns a problem for each entry whose Source an
// earlier entry has too. A device has one claim, so a recorder can't open
// it once for each entry.
func repeatedSources(sources []studio.SourceStatus) []problem {
	var problems []problem
	first := map[string]string{}
	for _, source := range sources {
		if source.Source == "" {
			continue
		}
		earlier, taken := first[source.Source]
		if !taken {
			first[source.Source] = source.Name
			continue
		}
		problems = append(problems, *failed(reasonSourceRepeated,
			"The entries %q and %q both select the Source %q, so put its channels in one entry", earlier, source.Name, source.Source))
	}
	return problems
}

// studioReady reports whether one pod can reach every Source of the
// Studio. A mixer that doesn't answer has no effect on it, because audio
// arrives over USB whether or not the network reaches the mixer.
func studioReady(wiringValid bool, sources []studio.SourceStatus, problems []problem) conditions.Condition {
	next := conditions.Condition{Type: conditionReady, Status: conditions.False}
	if !wiringValid {
		next.Reason, next.Message = reasonWiringInvalid, wiringInvalid
		return next
	}
	if len(problems) > 0 {
		next.Status, next.Reason, next.Message = worst(problems)
		return next
	}
	var places, nodes []string
	for _, source := range sources {
		places = append(places, fmt.Sprintf("%s is the Source %q on the node %q", source.Name, source.Source, source.Node))
		if !slices.Contains(nodes, source.Node) {
			nodes = append(nodes, source.Node)
		}
	}
	if len(nodes) > 1 {
		next.Reason = reasonSourcesOnSeveralNodes
		next.Message = "One pod can't reach every Source, because they are on different nodes: " + strings.Join(places, ", ")
		return next
	}
	next.Status, next.Reason, next.Message = conditions.True, reasonSourcesReady, strings.Join(places, ", ")+tapWarning(sources)
	return next
}

// tapWarning returns a sentence for the message of Ready when someone at
// the mixer can change a recording, and an empty string otherwise. It
// isn't a fault, because a person can want to record the mix.
func tapWarning(sources []studio.SourceStatus) string {
	var faded, muted, effects []string
	for _, source := range sources {
		for _, channel := range source.Channels {
			switch {
			case channel.FollowsFader():
				faded = append(faded, channel.Name)
			case channel.FollowsMute():
				muted = append(muted, channel.Name)
			}
		}
	}
	if len(faded) > 0 {
		effects = append(effects, "a mute or the fader changes "+list(faded))
	}
	if len(muted) > 0 {
		effects = append(effects, "a mute silences "+list(muted))
	}
	if len(effects) == 0 {
		return ""
	}
	return ". At the USB taps of the mixer, the mix changes what you record: " + strings.Join(effects, ", and ")
}

const wiringInvalid = "The wiring has a fault, which the WiringValid condition describes"

// worst returns the status and the reason of the first problem, and the
// messages of them all. A problem that is certain comes before one that
// the operator can't judge yet.
func worst(problems []problem) (status conditions.Status, reason, message string) {
	slices.SortStableFunc(problems, func(a, b problem) int { return strings.Compare(string(a.status), string(b.status)) })
	var messages []string
	for _, trouble := range problems {
		messages = append(messages, trouble.message)
	}
	return problems[0].status, problems[0].reason, strings.Join(messages, ". ")
}

// sentence capitalizes the first letter of an error's text for a
// condition.
func sentence(text string) string { return strings.ToUpper(text[:1]) + text[1:] }
