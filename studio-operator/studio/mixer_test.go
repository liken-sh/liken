package studio

import (
	"errors"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestCaptureJoinsTheRoutingWithTheInputNames(t *testing.T) {
	status := MixerStatus{
		Inputs: []MixerInput{{Number: 1, Name: "Kick"}, {Number: 2}},
		Behringer: &BehringerStatus{USB: []USBChannel{
			{Channel: 1, Signal: "Ch01", Input: 1, Tap: "PREEQ"},
			{Channel: 2, Signal: "Ch02", Input: 2, Tap: "POST"},
			{Channel: 3, Signal: "Bus1", Tap: "POST"},
		}},
	}
	cases := []struct {
		name    string
		channel int
		want    Capture
	}{
		{"a named input", 1, Capture{Signal: "Ch01", MixerName: "Kick", Tap: "PREEQ"}},
		{"an input with no name", 2, Capture{Signal: "Ch02", Tap: "POST"}},
		{"a bus", 3, Capture{Signal: "Bus1", Tap: "POST"}},
		{"a channel the mixer hasn't reported", 4, Capture{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := status.Capture(c.channel); got != c.want {
				t.Errorf("Capture(%d) = %+v, want %+v", c.channel, got, c.want)
			}
		})
	}
	if got := (MixerStatus{}).Capture(1); got != (Capture{}) {
		t.Errorf("Capture of a mixer nobody has read = %+v, want nothing", got)
	}
}

func TestSourceForFindsAnEntryByItsName(t *testing.T) {
	status := StudioStatus{Sources: []SourceStatus{{Name: "rack"}, {Name: "desk", SelectedSource: SelectedSource{Node: "node-1"}}}}
	if got, found := status.SourceFor("desk"); !found || got.Node != "node-1" {
		t.Errorf("SourceFor(desk) = %+v, %v, want the entry on node-1", got, found)
	}
	if _, found := status.SourceFor("attic"); found {
		t.Error("SourceFor(attic) found an entry, want none")
	}
}

func TestAMixerSpecHasTheAddressOfItsDriver(t *testing.T) {
	if got := (MixerSpec{Behringer: &Behringer{Address: "mixer.example.com"}}).Address(); got != "mixer.example.com" {
		t.Errorf("the address is %q, want the driver's", got)
	}
	if got := (MixerSpec{}).Address(); got != "" {
		t.Errorf("the address of a spec with no driver is %q, want none", got)
	}
}

// The client's cache finds an object by these values, and each path is
// the one that the CRD's group, scope, and plural give.
func TestAnObjectsPathAndMetadata(t *testing.T) {
	s := &Studio{Metadata: Metadata{Name: "practice-room", Namespace: "music", ResourceVersion: "7"}}
	m := &Mixer{Metadata: Metadata{Name: "rack"}}
	meta := s.GetObjectMeta()
	if got, want := StudioPath(meta.GetNamespace(), meta.GetName()), "/apis/studio.liken.sh/v1alpha1/namespaces/music/studios/practice-room"; got != want {
		t.Errorf("the path of the Studio is %s, want %s", got, want)
	}
	if got, want := MixerPath(m.GetObjectMeta().GetName()), "/apis/studio.liken.sh/v1alpha1/mixers/rack"; got != want {
		t.Errorf("the path of the Mixer is %s, want %s", got, want)
	}
	if got := meta.GetResourceVersion(); got != "7" {
		t.Errorf("the resource version is %q, want 7", got)
	}
}

func TestReadySourceTrustsOnlyACurrentReadyCondition(t *testing.T) {
	const reason, message = "NoMatch", "desk: nothing matches"
	ready := conditions.Condition{Type: ConditionReady, Status: conditions.True, ObservedGeneration: 2, Reason: "SourcesReady"}
	stale := ready
	stale.ObservedGeneration = 1
	failing := conditions.Condition{Type: ConditionReady, Status: conditions.False, ObservedGeneration: 2, Reason: reason, Message: message}
	cases := []struct {
		name  string
		held  []conditions.Condition
		entry string
		want  []string
	}{
		{"ready", []conditions.Condition{ready}, "desk", nil},
		{"an older generation", []conditions.Condition{stale}, "desk", []string{"generation 1", "generation 2"}},
		{"not ready", []conditions.Condition{failing}, "desk", []string{reason, message}},
		{"no condition", nil, "desk", []string{"practice-room", "Ready"}},
		{"no such entry", []conditions.Condition{ready}, "attic", []string{`"attic"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Studio{
				Metadata: Metadata{Name: "practice-room", Generation: 2},
				Status:   StudioStatus{Sources: []SourceStatus{{Name: "desk", SelectedSource: SelectedSource{Source: "desk-usb"}}}, Conditions: c.held},
			}
			got, err := s.ReadySource(c.entry)
			if c.want == nil && (err != nil || got.Source != "desk-usb") {
				t.Errorf("ReadySource = %+v, %v, want desk-usb", got, err)
			}
			for _, words := range c.want {
				if err == nil || !strings.Contains(err.Error(), words) || got.Source != "" {
					t.Errorf("ReadySource = %+v, %v, want an error that contains %s", got, err, words)
				}
			}
		})
	}
	var notReady *NotReadyError
	s := &Studio{Metadata: Metadata{Generation: 2}, Status: StudioStatus{Conditions: []conditions.Condition{failing}}}
	if _, err := s.ReadySource("desk"); !errors.As(err, &notReady) || notReady.Reason != reason {
		t.Errorf("the error is %v, want a NotReadyError with the reason %s", err, reason)
	}
}
