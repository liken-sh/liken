package studio

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// practiceRoom has a mixer and a second interface, and lists its
// channels out of number order, so a test sees which order a result has.
func practiceRoom(groups ...Group) StudioSpec {
	return StudioSpec{
		Sources: []SourceEntry{
			{Mixer: "rack", Channels: []Channel{
				{Number: 5, Name: "kick"},
				{Number: 2, Name: "snare"},
				{Number: 7, Name: "overhead-left"},
				{Number: 8, Name: "overhead-right"},
			}},
			{Name: "desk", Source: &SourceSelector{Class: "audio-source", Selector: "true"}, Channels: []Channel{
				{Number: 2, Name: "synth"},
			}},
		},
		Groups: groups,
	}
}

var (
	drums     = Group{Name: "drums", Members: []string{"overheads", "snare", "kick", "kick"}}
	overheads = Group{Name: "overheads", Members: []string{"overhead-right", "overhead-left"}}
)

func names(channels []WiredChannel) []string {
	var out []string
	for _, channel := range channels {
		out = append(out, channel.Name)
	}
	return out
}

func TestGroupsExpandInWiringOrderWithoutDuplicates(t *testing.T) {
	both := Group{Name: "everything", Members: []string{"synth", "drums", "overheads"}}
	wiring, err := Resolve(practiceRoom(drums, overheads, both))
	if err != nil {
		t.Fatalf("resolving the wiring: %v", err)
	}
	want := []GroupChannels{
		{Name: "drums", Channels: []string{"kick", "snare", "overhead-left", "overhead-right"}},
		{Name: "overheads", Channels: []string{"overhead-left", "overhead-right"}},
		{Name: "everything", Channels: []string{"kick", "snare", "overhead-left", "overhead-right", "synth"}},
	}
	if got := wiring.Groups(); !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %+v, want %+v", got, want)
	}
}

func TestAWiringFaultNamesTheEntry(t *testing.T) {
	repeatedAcrossSources := practiceRoom()
	repeatedAcrossSources.Sources[1].Channels[0].Name = "kick"
	repeatedNumber := practiceRoom()
	repeatedNumber.Sources[0].Channels[1].Number = 5
	repeatedSource := practiceRoom()
	repeatedSource.Sources[1].Name = "rack"
	cases := []struct {
		name         string
		spec         StudioSpec
		reason, what string
		message      []string
	}{
		{"a channel name on two sources", repeatedAcrossSources, ReasonRepeatedName, "kick", []string{`channel 5 of "rack"`, `channel 2 of "desk"`}},
		{"a group with the name of a channel", practiceRoom(Group{Name: "kick", Members: []string{"snare"}}), ReasonRepeatedName, "kick", []string{"a group"}},
		{"two groups with one name", practiceRoom(overheads, overheads), ReasonRepeatedName, "overheads", []string{"a group"}},
		{"two channels with one number", repeatedNumber, ReasonRepeatedNumber, "snare", []string{`"kick"`, "channel 5"}},
		{"two sources with one name", repeatedSource, ReasonRepeatedSource, "rack", []string{"spec.sources"}},
		{"an unknown member", practiceRoom(Group{Name: "drums", Members: []string{"kick", "cowbell"}}), ReasonUnknownMember, "drums", []string{`"cowbell"`}},
		{"a group in itself", practiceRoom(Group{Name: "loop", Members: []string{"loop"}}), ReasonGroupCycle, "loop", []string{"loop > loop"}},
		{"a cycle of groups", practiceRoom(
			Group{Name: "outer", Members: []string{"a"}},
			Group{Name: "a", Members: []string{"kick", "b"}},
			Group{Name: "b", Members: []string{"a"}},
		), ReasonGroupCycle, "a", []string{"a > b > a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Resolve(c.spec)
			var fault *WiringError
			if !errors.As(err, &fault) {
				t.Fatalf("Resolve returned %v, want a WiringError", err)
			}
			if fault.Reason != c.reason || fault.Name != c.what {
				t.Errorf("the fault is %s of %q, want %s of %q", fault.Reason, fault.Name, c.reason, c.what)
			}
			for _, words := range append(c.message, `"`+c.what+`"`) {
				if !strings.Contains(err.Error(), words) {
					t.Errorf("the message %q doesn't contain %s", err, words)
				}
			}
		})
	}
}

func TestSelectReturnsChannelsInWiringOrder(t *testing.T) {
	cases := []struct {
		name             string
		include, exclude []string
		want             []string
	}{
		{"no lists", nil, nil, []string{"kick", "snare", "overhead-left", "overhead-right", "synth"}},
		{"a group and a channel it has", []string{"synth", "overhead-left", "drums"}, nil, []string{"kick", "snare", "overhead-left", "overhead-right", "synth"}},
		{"a group without one channel", []string{"drums"}, []string{"snare"}, []string{"kick", "overhead-left", "overhead-right"}},
		{"everything without a group", nil, []string{"drums"}, []string{"synth"}},
		{"exclude applies after include", []string{"kick", "synth"}, []string{"drums"}, []string{"synth"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Select(practiceRoom(drums, overheads), c.include, c.exclude)
			if err != nil {
				t.Fatalf("selecting: %v", err)
			}
			if !slices.Equal(names(got), c.want) {
				t.Errorf("selected %v, want %v", names(got), c.want)
			}
		})
	}
}

func TestASelectedChannelHasItsSourceAndNumber(t *testing.T) {
	got, err := Select(practiceRoom(), []string{"synth", "snare"}, nil)
	if err != nil {
		t.Fatalf("selecting: %v", err)
	}
	want := []WiredChannel{{Source: "rack", Number: 2, Name: "snare"}, {Source: "desk", Number: 2, Name: "synth"}}
	if !slices.Equal(got, want) {
		t.Errorf("selected %+v, want %+v", got, want)
	}
}

func TestSelectRefusesWhatItCannotSelect(t *testing.T) {
	cases := []struct {
		name             string
		spec             StudioSpec
		include, exclude []string
		want             string
	}{
		{"an unknown include", practiceRoom(), []string{"cowbell"}, nil, `include names "cowbell"`},
		{"an unknown exclude", practiceRoom(), nil, []string{"cowbell"}, `exclude names "cowbell"`},
		{"nothing left", practiceRoom(drums, overheads), []string{"kick"}, []string{"drums"}, ErrNoChannels.Error()},
		{"faulty wiring", practiceRoom(Group{Name: "loop", Members: []string{"loop"}}), nil, nil, "loop > loop"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Select(c.spec, c.include, c.exclude)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Select returned %v and %v, want an error that contains %q", got, err, c.want)
			}
		})
	}
}
