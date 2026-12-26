package studio

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func synthSpec(returns ...string) StudioSpec {
	return StudioSpec{
		Sources: []SourceEntry{{Mixer: "rack", Channels: []Channel{{Number: 1, Name: "kick"}, {Number: 7, Name: "synth-left"}, {Number: 8, Name: "synth-right"}}}},
		Groups:  []Group{{Name: "synth-main", Members: []string{"synth-right", "synth-left"}}},
		Instruments: []Instrument{{
			Name: "synth", Synthesizer: "jv-2080", Returns: returns,
			PlayedFrom: []PlayedFrom{{Name: "keys", PortSelector: PortSelector{Class: "midi-port", Selector: "true"}}},
		}},
	}
}

func TestTheReturnsAreInTheOrderOfTheWiring(t *testing.T) {
	want := []InstrumentReturn{{Channel: "synth-left", Source: "rack", Number: 7}, {Channel: "synth-right", Source: "rack", Number: 8}}
	for _, returns := range [][]string{{"synth-right", "synth-left"}, {"synth-main"}, {"synth-main", "synth-left"}} {
		spec := synthSpec(returns...)
		wiring, err := Resolve(spec)
		if err != nil {
			t.Fatalf("resolving the wiring: %v", err)
		}
		if got, err := wiring.Returns(spec.Instruments[0]); err != nil || !slices.Equal(got, want) {
			t.Errorf("the returns %v are %+v, %v, want %+v", returns, got, err, want)
		}
	}
}

func TestAReturnWithAnUnknownNameIsAnError(t *testing.T) {
	spec := synthSpec("synth-left", "cowbell")
	wiring, err := Resolve(spec)
	if err != nil {
		t.Fatalf("a wrong return is a fault of the wiring: %v, want it apart, because it must not stop a recording", err)
	}
	var unknown *UnknownNameError
	if _, err := wiring.Returns(spec.Instruments[0]); !errors.As(err, &unknown) || unknown.Name != "cowbell" || !strings.HasPrefix(err.Error(), "returns names") {
		t.Errorf("the error is %v, want one that names cowbell", err)
	}
}

func TestAnInstrumentWithNoReturnsHasNoChannels(t *testing.T) {
	spec := synthSpec()
	wiring, _ := Resolve(spec)
	if got, err := wiring.Returns(spec.Instruments[0]); err != nil || got != nil {
		t.Errorf("the returns are %+v, %v, want none", got, err)
	}
}

// reported is a Studio whose operator has found the keyboard and not the
// synthesizer's OUT port.
func reported(status conditions.Status, observed int64) *Studio {
	s := &Studio{Metadata: Metadata{Name: "practice-room", Generation: 3}, Spec: synthSpec("synth-main")}
	s.Status.Instruments = []InstrumentStatus{{Name: "synth", Ports: []InstrumentPort{
		{Name: "keys", Role: RolePlayedFrom, Class: "midi-port", Selector: "k", MidiPort: "stage-keys", Node: "stage"},
		{Name: "in", Role: RoleIn, Class: "midi-port", Selector: "i", MidiPort: "stage-synth-in", Node: "stage"},
		{Name: "out", Role: RoleOut},
	}}}
	s.Status.Conditions = []conditions.Condition{{Type: ConditionInstrumentsReady, Status: status, ObservedGeneration: observed, Reason: "NoMatch", Message: "synth: out"}}
	return s
}

// One missing port must not hide the others, so a recorder can take the
// notes of the keyboard when the synthesizer is off.
func TestTheInstrumentsAreCurrentAlthoughTheyAreNotReady(t *testing.T) {
	got, err := reported(conditions.False, 3).CurrentInstruments()
	if err != nil || len(got) != 1 {
		t.Fatalf("the instruments are %+v, %v, want one", got, err)
	}
	ports := got[0].NotePorts()
	if len(ports) != 1 || ports[0].Name != "keys" {
		t.Errorf("the ports to record are %+v, want only the keyboard", ports)
	}
}

func TestInstrumentsThatTheOperatorHasNotSeenAreNotCurrent(t *testing.T) {
	unseen := reported(conditions.True, 3)
	unseen.Status.Conditions = nil
	for name, s := range map[string]*Studio{"an older spec": reported(conditions.True, 2), "no condition": unseen} {
		var notReady *NotReadyError
		if got, err := s.CurrentInstruments(); !errors.As(err, &notReady) || notReady.Reason != "" || got != nil {
			t.Errorf("%s gives %+v, %v, want a NotReadyError with no reason", name, got, err)
		}
	}
}

func TestAStudioWithoutInstrumentsHasNone(t *testing.T) {
	s := &Studio{Metadata: Metadata{Name: "practice-room", Generation: 1}}
	if got, err := s.CurrentInstruments(); got != nil || err != nil {
		t.Errorf("the instruments are %+v, %v, want none and no error", got, err)
	}
}

func TestATapSaysWhatChangesARecording(t *testing.T) {
	cases := map[string][2]bool{"AIN": {}, "PREEQ": {}, "PRE": {}, "": {}, "AIN+M": {false, true}, "PRE+M": {false, true}, "POST": {true, true}}
	for tap, want := range cases {
		c := Capture{Tap: tap}
		if got := [2]bool{c.FollowsFader(), c.FollowsMute()}; got != want {
			t.Errorf("the tap %q follows the fader and the mute: %v, want %v", tap, got, want)
		}
	}
}
