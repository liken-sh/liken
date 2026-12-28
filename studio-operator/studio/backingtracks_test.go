package studio

import (
	"errors"
	"reflect"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func phoneSpec(channels ...string) StudioSpec {
	spec := practiceRoom()
	spec.BackingTracks = []BackingTrack{{Name: "phone", Channels: channels}}
	return spec
}

// The left channel is the first of the track, which needn't be the first
// of the wiring.
func TestTheChannelsOfABackingTrackKeepTheirOrder(t *testing.T) {
	spec := phoneSpec("snare", "kick")
	wiring, err := Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	got, err := wiring.BackingChannels(spec.BackingTracks[0])
	want := []BackingChannel{{Channel: "snare", Source: "rack", Number: 2}, {Channel: "kick", Source: "rack", Number: 5}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the channels are %+v, %v, want %+v", got, err, want)
	}
}

func TestABackingTrackNamesOnlyChannels(t *testing.T) {
	cases := []struct{ name, channel string }{{"an unknown name", "cowbell"}, {"a group", "drums"}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := phoneSpec(c.channel)
			spec.Groups = []Group{{Name: "drums", Members: []string{"kick"}}}
			wiring, err := Resolve(spec)
			if err != nil {
				t.Fatal(err)
			}
			_, err = wiring.BackingChannels(spec.BackingTracks[0])
			var unknown *UnknownNameError
			if !errors.As(err, &unknown) || unknown.Name != c.channel || err.Error() != `channels names "`+c.channel+`", which is not a channel of the Studio` {
				t.Errorf("the error is %v, want an unknown channel %q", err, c.channel)
			}
		})
	}
}

func TestABackingTrackThatOnlyAProgramPlaysHasNoChannels(t *testing.T) {
	spec := phoneSpec()
	wiring, err := Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := wiring.BackingChannels(spec.BackingTracks[0]); got != nil || err != nil {
		t.Errorf("the channels are %+v, %v, want none", got, err)
	}
	if got := spec.BackingChannelNames(); got != nil {
		t.Errorf("the names are %v, want none", got)
	}
}

func TestTheSpecHasTheNamesOfTheBackingChannels(t *testing.T) {
	spec := phoneSpec("snare", "kick")
	spec.BackingTracks = append(spec.BackingTracks, BackingTrack{Name: "tablet", Channels: []string{"kick", "vocal"}})
	if got, want := spec.BackingChannelNames(), []string{"snare", "kick", "vocal"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the names are %v, want %v", got, want)
	}
}

func TestAReturnHasTheClassOfASinkByDefault(t *testing.T) {
	cases := []struct{ class, want string }{{"", "audio-sink"}, {"stage-sink", "stage-sink"}}
	for _, c := range cases {
		if got := (BackingReturns{Class: c.class}).ClassName(); got != c.want {
			t.Errorf("the class of %q is %q, want %q", c.class, got, c.want)
		}
	}
}

func reportedTracks(status conditions.Status, observed int64) *Studio {
	s := &Studio{Metadata: Metadata{Name: "practice-room", Generation: 2}, Spec: phoneSpec("kick")}
	s.Status.BackingTracks = []BackingTrackStatus{{Name: "phone"}}
	s.Status.Conditions = []conditions.Condition{{Type: ConditionBackingTracksReady, Status: status, ObservedGeneration: observed}}
	return s
}

func TestTheBackingTracksAreCurrentAlthoughTheyAreNotReady(t *testing.T) {
	got, err := reportedTracks(conditions.False, 2).CurrentBackingTracks()
	if err != nil || len(got) != 1 {
		t.Errorf("the tracks are %+v, %v, want the one in the status", got, err)
	}
}

func TestBackingTracksThatTheOperatorHasNotSeenAreNotCurrent(t *testing.T) {
	stale := reportedTracks(conditions.True, 1)
	unwritten := reportedTracks(conditions.True, 2)
	unwritten.Status.Conditions = nil
	for _, s := range []*Studio{stale, unwritten} {
		var notReady *NotReadyError
		if got, err := s.CurrentBackingTracks(); !errors.As(err, &notReady) || got != nil {
			t.Errorf("the tracks are %+v, %v, want a NotReadyError", got, err)
		}
	}
}

func TestAStudioWithoutBackingTracksHasNone(t *testing.T) {
	got, err := (&Studio{}).CurrentBackingTracks()
	if err != nil || got != nil {
		t.Errorf("the tracks are %+v, %v, want none", got, err)
	}
}

func TestAMixerSaysWhetherTheInputOfAChannelIsMuted(t *testing.T) {
	muted, open := true, false
	status := MixerStatus{
		Inputs: []MixerInput{{Number: 3, Muted: &muted}},
		Behringer: &BehringerStatus{
			Aux: &AuxInput{Name: "Phone", Muted: &open},
			USB: []USBChannel{{Channel: 1, Signal: "Ch03", Input: 3}, {Channel: 17, Signal: "AuxL"}, {Channel: 9, Signal: "Bus1"}},
		},
	}
	cases := []struct {
		name    string
		channel int
		want    *bool
	}{{"an input", 1, &muted}, {"the aux input", 17, &open}, {"a bus", 9, nil}, {"a channel with no routing", 2, nil}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := status.Muted(c.channel); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Muted(%d) = %v, want %v", c.channel, got, c.want)
			}
		})
	}
	if got := status.Capture(17).MixerName; got != "Phone" {
		t.Errorf("the mixer's name of channel 17 is %q, want the aux input's", got)
	}
}
