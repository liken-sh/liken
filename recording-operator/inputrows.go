package main

// The inputs of a Studio as a person thinks of them. A drum kit with three
// microphones is one row of the main page, one key, and one layer of a song.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// inputRow is an instrument, a backing track, a group of the Studio, a pair of
// a left and a right input, or one input.
type inputRow struct {
	name   string
	tracks []inputTrack
	// backing is true for a song that people play along to. Nobody records a
	// layer with it.
	backing bool
	// split means that the splitter can play the song. The mute of its input is
	// then the choice between the two, so only the key S changes it (songswitch.go).
	split bool
}

// inputTrack is one input of the audio interface.
type inputTrack struct {
	name   string
	number int
	// mixer and input say what a command mutes. input is empty for a signal
	// that isn't an input of a Mixer.
	mixer, input string
	// muted is nil until the mixer reported it, and tap is empty until then.
	muted *bool
	tap   studio.Capture
	// wanted is what a key asked for, until the mixer did it. It is nil without
	// such a key.
	wanted *bool
}

// mutedSoon returns the mute that a key asked for, or else what the mixer says.
func (t inputTrack) mutedSoon() *bool { return cmp.Or(t.wanted, t.muted) }

func (r inputRow) names() []string {
	var names []string
	for _, track := range r.tracks {
		names = append(names, track.name)
	}
	return names
}

func (r inputRow) has(track string) bool { return slices.Contains(r.names(), track) }

// print returns the small print of a row, such as "in 3·4".
func (r inputRow) print() string {
	var numbers []string
	for _, track := range r.tracks {
		numbers = append(numbers, strconv.Itoa(track.number))
	}
	return "in " + strings.Join(numbers, "·")
}

// mutable reports whether the mixer can mute the row. Without that, the row has
// no key.
func (r inputRow) mutable() bool {
	return !r.split && len(r.tracks) > 0 && !slices.ContainsFunc(r.tracks, func(t inputTrack) bool { return t.input == "" || t.muted == nil })
}

// muted reports whether nobody hears the row.
func (r inputRow) muted() bool {
	return !r.split && len(r.tracks) > 0 && !slices.ContainsFunc(r.tracks, func(t inputTrack) bool { return t.muted == nil || !*t.muted })
}

// mutedNext returns what the next key does: the opposite of the last one, also when
// the mixer hasn't done that yet.
func (r inputRow) mutedNext() bool {
	return slices.ContainsFunc(r.tracks, func(t inputTrack) bool { return !*t.mutedSoon() })
}

// unsafe returns why a mute would also change what is saved, or an empty
// string.
func (r inputRow) unsafe() string {
	for _, track := range r.tracks {
		switch {
		case track.tap.Tap == "":
			return fmt.Sprintf("A mute of %s could also silence its recording, because the mixer hasn't said where it takes the sound for USB", r.name)
		case track.tap.FollowsMute():
			return fmt.Sprintf("A mute of %s would also silence its recording, because the mixer sends it over USB after the mute", r.name)
		}
	}
	return ""
}

// inputRows returns the rows of a session's tracks from top to bottom, as the
// screen draws them: first the inputs in the order of their first tracks, and then
// the instruments in the order of the Studio.
func inputRows(tracks []recording.Track, from *studio.Studio, mixers []studio.Mixer) []inputRow {
	var units []inputUnit
	if from != nil {
		units = unitsOf(from)
	}
	wired := wiredInputs(from, mixers)
	rows := rowsOf(tracks, units)
	below := func(row inputRow) int {
		return slices.IndexFunc(units, func(u inputUnit) bool { return u.instrument && slices.ContainsFunc(u.tracks, row.has) })
	}
	slices.SortStableFunc(rows, func(a, b inputRow) int { return cmp.Compare(below(a), below(b)) })
	for _, row := range rows {
		for index, track := range row.tracks {
			if found, known := wired[track.name]; known {
				found.number = track.number
				row.tracks[index] = found
			}
		}
	}
	return rows
}

// markSplit marks the backing track that the splitter of a Recorder plays.
func markSplit(rows []inputRow, from *studio.Studio, play *recording.PlayAlong) {
	if from == nil || play == nil {
		return
	}
	for index, row := range rows {
		rows[index].split = row.backing && row.name == play.BackingTrack && slices.ContainsFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool {
			return t.Name == row.name && t.Playback != ""
		})
	}
}

// inputUnit is a set of tracks that belong together.
type inputUnit struct {
	name       string
	tracks     []string
	instrument bool
	backing    bool
}

// unitsOf returns what a Studio says about its channels. An instrument comes
// before a backing track, and a backing track before a group. Of the groups, the
// largest comes first, so the microphones of a kit are one row also when its
// overheads are a group in it.
func unitsOf(from *studio.Studio) []inputUnit {
	var units []inputUnit
	if instruments, err := from.CurrentInstruments(); err == nil {
		for _, each := range instruments {
			unit := inputUnit{name: each.Name, instrument: true}
			for _, back := range each.Returns {
				unit.tracks = append(unit.tracks, back.Channel)
			}
			units = append(units, unit)
		}
	}
	for _, each := range from.Spec.BackingTracks {
		units = append(units, inputUnit{name: each.Name, tracks: each.Channels, backing: true})
	}
	if wiring, err := studio.Resolve(from.Spec); err == nil {
		units = append(units, groupUnits(wiring.Groups())...)
	}
	return units
}

func groupUnits(groups []studio.GroupChannels) []inputUnit {
	groups = slices.Clone(groups)
	slices.SortStableFunc(groups, func(a, b studio.GroupChannels) int { return cmp.Compare(len(b.Channels), len(a.Channels)) })
	var units []inputUnit
	for _, group := range groups {
		units = append(units, inputUnit{name: group.Name, tracks: group.Channels})
	}
	return units
}

// unitsOfSession is the same for a session that is over, from its snapshot.
func unitsOfSession(taken *recording.Snapshot) []inputUnit {
	var units []inputUnit
	for _, each := range taken.Instruments {
		units = append(units, inputUnit{name: each.Name, tracks: each.Returns})
	}
	entry := studio.SourceEntry{Name: taken.Source}
	for _, channel := range taken.Channels {
		entry.Channels = append(entry.Channels, studio.Channel(channel))
	}
	spec := studio.StudioSpec{Sources: []studio.SourceEntry{entry}}
	for _, group := range taken.Groups {
		spec.Groups = append(spec.Groups, studio.Group(group))
	}
	if wiring, err := studio.Resolve(spec); err == nil {
		units = append(units, groupUnits(wiring.Groups())...)
	}
	return units
}

// rowsOf gives each track to the first unit that has it. A unit whose tracks
// already belong to another one, or that has every track, makes no row.
func rowsOf(tracks []recording.Track, units []inputUnit) []inputRow {
	place := map[string]int{}
	for index, track := range tracks {
		place[track.Name] = index
	}
	taken := make([]bool, len(tracks))
	type placed struct {
		at  int
		row inputRow
	}
	var rows []placed
	take := func(name string, backing bool, places []int) {
		row := inputRow{name: name, backing: backing}
		for _, at := range places {
			taken[at] = true
			row.tracks = append(row.tracks, inputTrack{name: tracks[at].Name, number: tracks[at].Number})
		}
		rows = append(rows, placed{slices.Min(places), row})
	}
	for _, unit := range units {
		var places []int
		for _, name := range unit.tracks {
			if at, known := place[name]; known && !taken[at] {
				places = append(places, at)
			}
		}
		if len(places) == 0 || len(places) < len(unit.tracks) || len(places) == len(tracks) && len(places) > 1 {
			continue
		}
		take(unit.name, unit.backing, places)
	}
	for at, track := range tracks {
		if taken[at] {
			continue
		}
		base, left := strings.CutSuffix(track.Name, "-left")
		if right, known := place[base+"-right"]; left && known && !taken[right] {
			take(base, false, []int{at, right})
			continue
		}
		take(track.Name, false, []int{at})
	}
	slices.SortStableFunc(rows, func(a, b placed) int { return cmp.Compare(a.at, b.at) })
	out := make([]inputRow, 0, len(rows))
	for _, each := range rows {
		out = append(out, each.row)
	}
	return out
}

// wiredInputs returns what the mixers say about each channel of a Studio.
func wiredInputs(from *studio.Studio, mixers []studio.Mixer) map[string]inputTrack {
	inputs := map[string]inputTrack{}
	if from == nil {
		return inputs
	}
	for _, entry := range from.Spec.Sources {
		at := slices.IndexFunc(mixers, func(m studio.Mixer) bool { return entry.Mixer != "" && m.Metadata.Name == entry.Mixer })
		if at < 0 {
			continue
		}
		reported := mixers[at].Status
		for _, channel := range entry.Channels {
			inputs[channel.Name] = inputTrack{
				name: channel.Name, mixer: entry.Mixer, input: inputKey(reported, channel.Number),
				muted: reported.Muted(channel.Number), tap: reported.Capture(channel.Number),
			}
		}
	}
	return inputs
}

// inputKeyOf returns the key of an input with a number.
func inputKeyOf(number int) string { return strconv.Itoa(number) }

// inputKey returns the key of a channel's input in status.commands.mute of its
// Mixer, or an empty string for another signal.
func inputKey(reported studio.MixerStatus, channel int) string {
	if reported.Behringer == nil {
		return ""
	}
	at := slices.IndexFunc(reported.Behringer.USB, func(u studio.USBChannel) bool { return u.Channel == channel })
	switch {
	case at < 0:
		return ""
	case reported.Behringer.USB[at].Input > 0:
		return inputKeyOf(reported.Behringer.USB[at].Input)
	case strings.HasPrefix(reported.Behringer.USB[at].Signal, "Aux"):
		return studio.AuxInputKey
	}
	return ""
}
