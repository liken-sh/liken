package studio

import (
	"errors"
	"reflect"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestPlaybackHasTheClassOfASinkByDefault(t *testing.T) {
	cases := []struct{ class, want string }{{"", "audio-sink"}, {"stage-sink", "stage-sink"}}
	for _, c := range cases {
		if got := (Playback{Class: c.class}).ClassName(); got != c.want {
			t.Errorf("the class of %q is %q, want %q", c.class, got, c.want)
		}
	}
}

func TestAPlaybackByItsName(t *testing.T) {
	spec := StudioSpec{Playback: []Playback{{Name: "click", Channels: []int{14}}, {Name: "computer", Channels: []int{15, 16}}}}
	if got := spec.PlaybackNamed("computer"); got == nil || !reflect.DeepEqual(got.Channels, []int{15, 16}) {
		t.Errorf("the playback is %+v, want the one on 15 and 16", got)
	}
	if got := spec.PlaybackNamed("tablet"); got != nil {
		t.Errorf("the playback is %+v, want none", got)
	}
}

func reportedPlayback(status conditions.Status, observed int64) *Studio {
	s := &Studio{Metadata: Metadata{Name: "practice-room", Generation: 2}, Spec: StudioSpec{Playback: []Playback{{Name: "computer"}}}}
	s.Status.Playback = []PlaybackStatus{{Name: "computer"}}
	s.Status.Conditions = []conditions.Condition{{Type: ConditionPlaybackReady, Status: status, ObservedGeneration: observed}}
	return s
}

func TestThePlaybackIsCurrentAlthoughItIsNotReady(t *testing.T) {
	got, err := reportedPlayback(conditions.False, 2).CurrentPlayback()
	if err != nil || len(got) != 1 {
		t.Errorf("the playback is %+v, %v, want the one in the status", got, err)
	}
	if got, err := (&Studio{}).CurrentPlayback(); got != nil || err != nil {
		t.Errorf("a Studio without playback has %+v, %v, want none", got, err)
	}
}

func TestPlaybackThatTheOperatorHasNotSeenIsNotCurrent(t *testing.T) {
	var notReady *NotReadyError
	if got, err := reportedPlayback(conditions.True, 1).CurrentPlayback(); !errors.As(err, &notReady) || got != nil {
		t.Errorf("the playback is %+v, %v, want a NotReadyError", got, err)
	}
}

func TestTheInputsThatTakeAUSBChannel(t *testing.T) {
	status := MixerStatus{Inputs: []MixerInput{{Number: 9, FromUSB: 15}, {Number: 15}, {Number: 16, FromUSB: 15}}}
	if got := status.InputsFrom(15); len(got) != 2 || got[0].Number != 9 || got[1].Number != 16 {
		t.Errorf("the inputs are %+v, want 9 and 16", got)
	}
}
