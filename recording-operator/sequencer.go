package main

// The Sequencers of midi-operator, as far as the page, the access of its keys, and
// the notes of a session need them. Each one is a program that plays an instrument on a MidiClock.

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const sequencersGroup, sequencersVersion = "midi.liken.sh", "v1alpha1"

var sequencersResource = schema.GroupVersionResource{Group: sequencersGroup, Version: sequencersVersion, Resource: "sequencers"}

func sequencerPath(namespace, name string) string {
	return "/apis/" + sequencersGroup + "/" + sequencersVersion + "/namespaces/" + namespace + "/sequencers/" + name
}

type sequencer struct {
	Metadata recording.Metadata `json:"metadata"`
	Spec     sequencerSpec      `json:"spec"`
	Status   struct {
		Node string `json:"node,omitempty"`
		// Port is the MidiPort with what it plays. It is there while the pod of the
		// Sequencer restarts, and when it's muted.
		Port       string                 `json:"port,omitempty"`
		Patterns   []sequencerPattern     `json:"patterns,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

type sequencerSpec struct {
	Clock string `json:"clock"`
	// Plays has either the name of a Synthesizer or a selector. A program that only
	// listens has neither.
	Plays struct {
		Synthesizer string `json:"synthesizer,omitempty"`
		Selector    string `json:"selector,omitempty"`
		Channel     int    `json:"channel"`
	} `json:"plays"`
	// Hears has the other ports that the program reads.
	Hears []struct{} `json:"hears,omitempty"`
	// Files is there for a program that plays somebody's files.
	Files *struct{} `json:"files,omitempty"`
	// Pattern is empty when the program plays its own default.
	Pattern string `json:"pattern,omitempty"`
	Muted   bool   `json:"muted,omitempty"`
}

// sequencerPattern is something that the program can play. One without a meter
// plays in every meter.
type sequencerPattern struct {
	Name  string `json:"name"`
	Style string `json:"style,omitempty"`
	Beats int    `json:"beats,omitempty"`
	Unit  int    `json:"unit,omitempty"`
}

// cables is how many virtual cables midi-operator gives the program: one for the clock and
// the notes, and one for each port that it hears.
func (s sequencer) cables() int64 { return 1 + int64(len(s.Spec.Hears)) }

func (p sequencerPattern) fits(tempo recording.Tempo) bool {
	return p.Beats == 0 || p.Beats == tempo.Beats && p.Unit == tempo.Unit
}

// canPlay reports whether it can play a Synthesizer. With a selector, it can be any.
func (s sequencer) canPlay(synthesizer string) bool {
	return s.Spec.Plays.Selector != "" || s.Spec.Plays.Synthesizer != "" && s.Spec.Plays.Synthesizer == synthesizer
}

// pattern is what it plays. Until somebody chooses, that is the first one of its list.
func (s sequencer) pattern(tempo recording.Tempo) string {
	name := s.chosen(tempo)
	if name == "" && len(s.Status.Patterns) > 0 {
		return s.Status.Patterns[0].Name
	}
	return name
}

// chosen is what somebody chose. Without a choice, a player of files plays the first one
// that fits the clock. Its status.pattern says so too, but in the meter of the last run while
// the clock stands.
func (s sequencer) chosen(tempo recording.Tempo) string {
	if s.Spec.Pattern == "" && s.Spec.Files != nil {
		if fitting := s.fitting(tempo); len(fitting) > 0 {
			return fitting[0].Name
		}
	}
	return s.Spec.Pattern
}

// followersOf returns the Sequencers in a namespace that follow a MidiClock, by
// their names.
func followersOf(clock, namespace string, all []sequencer) []sequencer {
	found := slices.DeleteFunc(slices.Clone(all), func(s sequencer) bool {
		return s.Spec.Clock != clock || s.Metadata.Namespace != namespace || s.Metadata.DeletionTimestamp != nil
	})
	slices.SortFunc(found, func(a, b sequencer) int { return cmp.Compare(a.Metadata.Name, b.Metadata.Name) })
	return found
}

// anotherPattern returns the pattern that comes by steps after the chosen one
// among those that fit, and false when there is no other one.
func (s sequencer) anotherPattern(tempo recording.Tempo, by int) (string, bool) {
	fitting := s.fitting(tempo)
	at := slices.IndexFunc(fitting, func(p sequencerPattern) bool { return p.Name == s.pattern(tempo) })
	switch {
	case len(fitting) == 0 || len(fitting) == 1 && at == 0:
		return "", false
	case at < 0 && by > 0:
		at = -1
	case at < 0:
		at = 0
	}
	return fitting[(at+by+len(fitting))%len(fitting)].Name, true
}

// anotherStyle returns the first pattern of the style that comes by steps after
// the chosen one, and false when there is no other style.
func (s sequencer) anotherStyle(tempo recording.Tempo, by int) (string, bool) {
	fitting := s.fitting(tempo)
	var styles []string
	style := ""
	for _, each := range fitting {
		if !slices.Contains(styles, each.Style) {
			styles = append(styles, each.Style)
		}
		if each.Name == s.pattern(tempo) {
			style = each.Style
		}
	}
	if len(styles) < 2 {
		return "", false
	}
	at := slices.Index(styles, style)
	if at < 0 && by < 0 {
		at = 0
	}
	next := styles[(at+by+len(styles))%len(styles)]
	return fitting[slices.IndexFunc(fitting, func(p sequencerPattern) bool { return p.Style == next })].Name, true
}

func (s sequencer) fitting(tempo recording.Tempo) []sequencerPattern {
	return slices.DeleteFunc(slices.Clone(s.Status.Patterns), func(p sequencerPattern) bool { return !p.fits(tempo) })
}

// playing returns the words of the row for what the program plays, and none while
// nobody knows, as for drums without a choice. A name in the API has hyphens, and a
// person reads spaces.
func (s sequencer) playing(tempo recording.Tempo) []string {
	name := s.chosen(tempo)
	if name == "" {
		return nil
	}
	for _, each := range s.Status.Patterns {
		if each.Name == name && each.Style != "" {
			name = each.Style + " · " + each.Name
		}
	}
	return []string{strings.ReplaceAll(name, "-", " ")}
}

// holdsChannel reports whether it plays its channel, or will as soon as it has started. The
// channel of one that somebody has to repair is free for a person.
func (s sequencer) holdsChannel(tempo recording.Tempo) bool {
	words, passing := s.unready(tempo, func(trouble string) string { return trouble })
	return words == "" || passing
}

// unready returns in a few words why it doesn't play, and what to do about it.
// passing means that nobody has to do anything. The text is empty for one that
// plays, and the Ready condition has the long form. advice adds how to get to a pattern
// that fits.
func (s sequencer) unready(tempo recording.Tempo, advice func(trouble string) string) (words string, passing bool) {
	ready, _ := conditions.Find(s.Status.Conditions, "Ready")
	if ready.Status == conditions.True {
		return "", false
	}
	switch ready.Reason {
	case "", "Starting":
		return "starting", true
	case "ClockNotFound":
		return "can't find the MidiClock " + s.Spec.Clock, false
	case "ClockNotReady":
		return "the MidiClock " + s.Spec.Clock + " isn't ready", false
	case "SynthesizerNotFound":
		return "no synthesizer has the name " + s.Spec.Plays.Synthesizer + ": correct it in the Sequencer", false
	case "InvalidSelector", "NoMatch":
		return "a MIDI port is missing: connect the instrument, or correct the Sequencer", false
	case "SeveralMatches":
		return "several MIDI ports match: correct the Sequencer", false
	case "DifferentMachines":
		return "its instruments and the clock aren't on one machine", false
	case "NodeNotReady":
		return "its machine isn't ready", false
	case "NoFreeCable":
		return "its machine has too few free virtual MIDI cables", false
	case "ImagePullFailed":
		return "can't get its program: correct the image of the Sequencer", false
	case "ContainerRestarting":
		return "its program keeps stopping: read the log of its pod", false
	case "ChannelNotReceived":
		target := cmp.Or(s.Spec.Plays.Synthesizer, "the instrument")
		return target + " has no sound on MIDI channel " + strconv.Itoa(s.Spec.Plays.Channel) + ": select one that does", false
	case "PatternNotFound", "MeterNotPlayed":
		if s.has(s.pattern(tempo), tempo) {
			// The status is behind the key.
			return "starting", true
		}
		if ready.Reason == "PatternNotFound" {
			return advice("doesn't have this pattern"), false
		}
		return advice("doesn't play in " + meterOf(tempo)), false
	}
	first, _, _ := strings.Cut(ready.Message, ". ")
	return cmp.Or(first, "isn't ready: read its Ready condition"), false
}
