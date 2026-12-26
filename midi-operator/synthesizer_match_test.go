package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/midi-operator/roland"
)

// Let the pod publish the ports, then leave the matcher on its own.
func synthMatcher(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	stop := w.startNode(t, stage, w.router)
	stop()
	w.startMatcher(t)
	return w
}

const returnPortName = "stage-usb-1397-00d4-0123-port-1-source"

func onInterface() synthesizerSpec {
	return synthesizerSpec{MidiIn: connectionEnd{synthSelector}, MidiOut: &connectionEnd{synthSelector}}
}

func (w *world) matchInstrument(t *testing.T, spec synthesizerSpec) synthesizerObject {
	t.Helper()
	w.api.put(synthesizersPath, "rack", synthesizerObject{Metadata: metadata{Name: "rack"}, Spec: spec})
	settle()
	return stored[synthesizerObject](t, w.api, synthesizersPath, "rack")
}

func TestSynthesizerJacks(t *testing.T) {
	cases := []struct {
		name                      string
		out                       *connectionEnd
		node, port, reason, event string
		status                    conditions.Status
	}{
		{"both jacks", &connectionEnd{synthSelector}, stage, returnPortName, reasonPortsFound, "Normal", conditions.True},
		{"only MIDI IN", nil, stage, "", reasonPortsFound, "Normal", conditions.True},
		{"missing MIDI OUT", &connectionEnd{"false"}, "", "", reasonNoMatch, "Warning", conditions.False},
		{"several sources", &connectionEnd{"true"}, "", "", reasonSeveralMatches, "Warning", conditions.False},
		{"invalid selector", &connectionEnd{"=="}, "", "", reasonInvalidSelector, "Warning", conditions.False},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := synthMatcher(t)
				item := w.matchInstrument(t, synthesizerSpec{MidiIn: connectionEnd{synthSelector}, MidiOut: c.out})
				if item.Status.Node != c.node || item.Status.Ports != (synthPorts{In: synthPort, Out: c.port}) {
					t.Errorf("the matcher chose %+v on %q, want %s and %q on %q", item.Status.Ports, item.Status.Node, synthPort, c.port, c.node)
				}
				got, _ := conditions.Find(item.Status.Conditions, conditionPortsFound)
				if got.Status != c.status || got.Reason != c.reason || got.ObservedGeneration != item.Metadata.Generation {
					t.Errorf("PortsFound is %+v, want %s with reason %s at generation %d", got, c.status, c.reason, item.Metadata.Generation)
				}
				events := w.api.recorded.About(synthesizerKind, "rack")
				if len(events) != 1 || events[0].Type != c.event || events[0].Reason != c.reason || events[0].Message != got.Message {
					t.Errorf("got Events %+v, want one %s with reason %s and message %q", events, c.event, c.reason, got.Message)
				}
			})
		})
	}
}

func reportSound(t *testing.T, w *world, item synthesizerObject) synthesizerObject {
	t.Helper()
	written, err := patchSynthesizer(synthClient(w), memo.New(), nodeManager, &item, func(s *synthesizerObject) bool {
		s.Status.Manufacturer, s.Status.Model, s.Status.Mode = "Roland", "JV-2080", "Performance"
		s.Status.Selection = &roland.Sound{Group: "USER", Number: 1, Name: "Harbor Set"}
		s.Status.Parts = []roland.Part{
			{Number: 1, Channel: 1, Patch: &roland.Sound{Group: "PR-A", Number: 3, Name: "Warm Piano"}, Level: 100, Pan: -15, Output: "Mix"},
			{Number: 10, Channel: 10, RhythmSet: &roland.Sound{Group: "USER", Number: 1, Name: "Room Kit"}, Level: 110, Output: "Mix"},
		}
		s.Status.Roland = &roland.Settings{DeviceID: 17, Effects: true, ControlChannel: 16, ClockSource: "Internal", Tempo: 120}
		conditions.Set(&s.Status.Conditions, conditions.Condition{Type: conditionReachable, Status: conditions.True, Reason: reasonAnswered, ObservedGeneration: s.Metadata.Generation})
		s.Status.Results.Select = &selectResult{ID: "first", Result: "Confirmed", Reason: "SelectionConfirmed"}
		return true
	})
	must(t, err)
	if !written {
		t.Fatal("the operator did not write its observations")
	}
	return item
}

func TestAReassignmentClearsThePreviousSoundAndKeepsTheCommand(t *testing.T) {
	cases := []struct {
		name         string
		change       func(*testing.T, *world)
		node, reason string
	}{
		{"node offline", func(t *testing.T, w *world) { w.setReady(stage, false) }, "", reasonNodeNotReady},
		{"port gone", func(t *testing.T, w *world) { w.api.remove(portsPath, returnPortName) }, "", reasonNoMatch},
		{"new device ID", func(t *testing.T, w *world) {
			spec := onInterface()
			spec.Roland.DeviceID = 19
			w.matchInstrument(t, spec)
		}, stage, reasonPortsFound},
		{"new return port", func(t *testing.T, w *world) {
			w.api.remove(portsPath, returnPortName)
			w.api.put(portsPath, "second", port("second", stage, midiPortStatus{Direction: source, Vendor: "1397"}))
		}, stage, reasonPortsFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := synthMatcher(t)
				old := w.matchInstrument(t, onInterface())
				command := &selectCommand{ID: "first", At: time.Now().Format(time.RFC3339Nano), Performance: &soundChoice{Group: "USER", Number: 1}}
				client := old
				_, err := patchSynthesizer(synthClient(w), nil, "client", &client, func(s *synthesizerObject) bool {
					s.Status.Commands.Select = command
					return true
				})
				must(t, err)
				// The node has yet to receive the watch event for the command.
				reported := reportSound(t, w, old)
				c.change(t, w)
				settle()
				got := stored[synthesizerObject](t, w.api, synthesizersPath, "rack")
				found, _ := conditions.Find(got.Status.Conditions, conditionPortsFound)
				if got.Status.Node != c.node || found.Reason != c.reason || found.ObservedGeneration != got.Metadata.Generation {
					t.Errorf("the matcher wrote %+v, want node %q and reason %s at generation %d", got.Status, c.node, c.reason, got.Metadata.Generation)
				}
				want := synthesizerStatus{Node: c.node, Ports: got.Status.Ports, Conditions: []conditions.Condition{found}, Commands: client.Status.Commands, Results: reported.Status.Results}
				if !reflect.DeepEqual(got.Status, want) {
					t.Errorf("the new assignment has %+v, want %+v", got.Status, want)
				}
			})
		})
	}
}

func TestAnotherMatchingJackDoesNotInterruptAnInstrument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := synthMatcher(t)
		item := reportSound(t, w, w.matchInstrument(t, onInterface()))
		w.api.put(portsPath, "spare", port("spare", stage, midiPortStatus{Direction: destination, Vendor: "1397"}))
		settle()
		got := stored[synthesizerObject](t, w.api, synthesizersPath, "rack")
		found, _ := conditions.Find(got.Status.Conditions, conditionPortsFound)
		if !strings.Contains(found.Message, "spare") || found.Status != conditions.True {
			t.Errorf("PortsFound is %+v, want True and the spare port", found)
		}
		conditions.Set(&item.Status.Conditions, found)
		if !reflect.DeepEqual(got.Status, item.Status) {
			t.Errorf("the matcher changed the instrument's report to %+v, want %+v", got.Status, item.Status)
		}
	})
}

func TestADeletedInstrumentCannotReceiveAReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := synthMatcher(t)
		item := w.matchInstrument(t, onInterface())
		w.api.remove(synthesizersPath, "rack")
		written, err := patchSynthesizer(synthClient(w), nil, nodeManager, &item, func(s *synthesizerObject) bool {
			s.Status.Manufacturer = "Roland"
			return true
		})
		if written || !errors.Is(err, apiclient.ErrNotFound) {
			t.Errorf("written %v, error %v, want no write and NotFound", written, err)
		}
	})
}

func TestSynthesizerOnTwoMachines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := synthMatcher(t)
		w.setReady(booth, true)
		w.api.remove(portsPath, returnPortName)
		w.api.put(portsPath, "booth-out", port("booth-out", booth, midiPortStatus{Direction: source, Vendor: "1397"}))
		item := w.matchInstrument(t, onInterface())
		found, _ := conditions.Find(item.Status.Conditions, conditionPortsFound)
		if item.Status.Node != "" || found.Status != conditions.False || found.Reason != reasonDifferentMachines || !strings.Contains(found.Message, "booth-out") {
			t.Errorf("the matcher assigned a split cable to %q with %+v", item.Status.Node, found)
		}
	})
}

func TestSynthesizerReportsOnlyAfterTheWriteSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := synthMatcher(t)
		w.api.mu.Lock()
		w.api.refuseStatus = 1
		w.api.mu.Unlock()
		w.matchInstrument(t, onInterface())
		if got := w.api.recorded.About(synthesizerKind, "rack"); len(got) != 0 {
			t.Errorf("posted Events for a refused write: %+v", got)
		}
		time.Sleep(matcherRetry)
		synctest.Wait()
		if got := w.api.recorded.About(synthesizerKind, "rack"); len(got) != 1 || got[0].Reason != reasonPortsFound {
			t.Errorf("got Events %+v after the retry, want one PortsFound", got)
		}
		before := w.api.writeCount()
		w.setReady(booth, true)
		settle()
		if got := w.api.writeCount() - before; got != 0 {
			t.Errorf("the matcher wrote %d times for an unchanged assignment", got)
		}
	})
}
