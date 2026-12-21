package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestAStudioReportsItsWiringAndItsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		w.mixer.Preset("/routing/usb/02/src", 26)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)

		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionWiringValid, conditions.True, reasonNamesResolved)
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourcesReady, `"rack-usb"`, `"node-1"`)
		if want := []studio.GroupChannels{{Name: "drums", Channels: []string{"kick", "snare"}}}; !reflect.DeepEqual(got.Groups, want) {
			t.Errorf("the groups are %+v, want %+v", got.Groups, want)
		}
		want := []studio.SourceStatus{{
			Name:           "rack",
			SelectedSource: studio.SelectedSource{Class: sourceClass, Selector: rackSelector, Source: "rack-usb", Node: "node-1"},
			Channels: []studio.ChannelStatus{
				{Number: 1, Name: "kick", Capture: studio.Capture{Signal: "Ch01", MixerName: "Kick In", Tap: "PREEQ"}},
				{Number: 2, Name: "snare", Capture: studio.Capture{Signal: "Bus1", Tap: "PREEQ"}},
			},
		}}
		if !reflect.DeepEqual(got.Sources, want) {
			t.Errorf("the sources are %+v, want %+v", got.Sources, want)
		}
	})
}

// recording-operator reads the fields of an embedded struct at the top
// level of an entry, as the CRD declares them.
func TestTheStatusFieldsAreAtTheTopOfTheirEntry(t *testing.T) {
	entry := clone(studio.SourceStatus{
		Name: "rack", SelectedSource: studio.SelectedSource{Class: "c", Selector: "s", Source: "rack-usb", Node: "node-1"},
		Channels: []studio.ChannelStatus{{Number: 1, Name: "kick", Capture: studio.Capture{Signal: "Ch01", MixerName: "Kick", Tap: "POST"}}},
	})
	want := map[string]any{
		"name": "rack", "class": "c", "selector": "s", "source": "rack-usb", "node": "node-1",
		"channels": []any{map[string]any{"number": 1.0, "name": "kick", "signal": "Ch01", "mixerName": "Kick", "tap": "POST"}},
	}
	if !reflect.DeepEqual(entry, want) {
		t.Errorf("the entry encodes as %v, want %v", entry, want)
	}
}

func TestAWiringFaultMakesTheStudioNotReady(t *testing.T) {
	cases := []struct {
		name   string
		groups []studio.Group
		reason string
		words  string
	}{
		{"a cycle", []studio.Group{{Name: "a", Members: []string{"b"}}, {Name: "b", Members: []string{"a"}}}, studio.ReasonGroupCycle, "a > b > a"},
		{"an unknown member", []studio.Group{{Name: "drums", Members: []string{"cowbell"}}}, studio.ReasonUnknownMember, `"cowbell"`},
		{"a repeated name", []studio.Group{{Name: "kick", Members: []string{"snare"}}}, studio.ReasonRepeatedName, `"kick"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(studio.MixersPath, rackMixer())
				faulty := practiceRoom()
				faulty.Spec.Groups = c.groups
				w.api.put(studio.StudiosPath, faulty)
				w.run(t)

				got := w.api.studio(t, "practice-room").Status
				expectCondition(t, got.Conditions, conditionWiringValid, conditions.False, c.reason, c.words)
				expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonWiringInvalid)
				if got.Groups != nil {
					t.Errorf("the groups are %+v, want none", got.Groups)
				}
				if got.Sources[0].Source != "rack-usb" {
					t.Errorf("the source is %q, want rack-usb in spite of the fault", got.Sources[0].Source)
				}

				w.api.put(studio.StudiosPath, practiceRoom())
				w.waitForIdle()
				expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
			})
		})
	}
}

// A Source that is unplugged leaves the cluster with its device, and
// comes back under the same name.
func TestASourceThatLeavesAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)

		w.api.put(slicesPath, slice("node-1"))
		w.api.remove(sourcesPath, "rack-usb")
		w.waitForIdle()
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonNoMatch, "rack", sourceClass)
		if source := got.Sources[0]; source.Source != "" || source.Node != "" || source.Selector != rackSelector {
			t.Errorf("the entry is %+v, want the selector with no source and no node", source)
		}
		if got.Sources[0].Channels[0].Signal != "Ch01" {
			t.Errorf("the channel is %+v, want what the mixer reports over the network", got.Sources[0].Channels[0])
		}

		w.api.put(slicesPath, slice("node-1", rackDevice()))
		w.api.put(sourcesPath, readySource("rack-usb", "node-1"))
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)

		var reasons []string
		for _, event := range w.api.recorded.About(studio.StudioKind, "practice-room") {
			reasons = append(reasons, event.Type+" "+event.Reason)
		}
		for _, want := range []string{"Normal " + reasonSourcesReady, "Warning " + reasonNoMatch} {
			if !slices.Contains(reasons, want) {
				t.Errorf("the Events are %v, want one that is %s", reasons, want)
			}
		}
	})
}

func TestASourceThatIsNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(sourcesPath, sourceWith("rack-usb", "node-1", conditions.Condition{Type: conditionReady, Status: conditions.False, Reason: "NodeLost", Message: "the node is gone"}))
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonSourceNotReady, `"rack-usb"`, "the node is gone")
		if got.Sources[0].Source != "rack-usb" {
			t.Errorf("the source is %q, want the one that isn't ready", got.Sources[0].Source)
		}

		w.api.put(sourcesPath, readySource("rack-usb", "node-1"))
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
	})
}

func TestSourcesOnTwoNodesAreNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(slicesPath, slice("node-2", deskDevice()))
		w.api.put(sourcesPath, readySource("desk-usb", "node-2"))
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, withDesk(practiceRoom()))
		w.run(t)
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonSourcesOnSeveralNodes, `"node-1"`, `"node-2"`, "rack", "desk")
		if want := (studio.ChannelStatus{Number: 1, Name: "synth"}); got.Sources[1].Channels[0] != want {
			t.Errorf("the channel of an interface that isn't a mixer is %+v, want %+v", got.Sources[1].Channels[0], want)
		}

		// Someone moves the second interface to the first node.
		w.api.put(slicesPath, slice("node-2"))
		w.api.put(slicesPath, slice("node-1", rackDevice(), deskDevice()))
		w.api.put(sourcesPath, readySource("desk-usb", "node-1"))
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
	})
}

// A mixer that nobody can reach still sends audio over USB.
func TestAnUnreachableMixerLeavesTheStudioReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		before := w.api.studio(t, "practice-room").Status

		w.mixer.Off()
		time.Sleep(time.Minute)
		synctest.Wait()
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReachable, conditions.False, reasonUnreachable, "/xinfo")
		if after := w.api.studio(t, "practice-room").Status; !reflect.DeepEqual(after, before) {
			t.Errorf("the status of the Studio changed from %+v to %+v, want no change", before, after)
		}
	})
}

func TestAStudioNamesAMixerThatDoesNotExist(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.False, reasonMixerNotFound, `"rack"`)

		w.api.put(studio.MixersPath, rackMixer())
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
	})
}

// Two entries with problems are both in the message, and one that is
// certain gives the condition its reason.
func TestEveryEntryWithAProblemIsInTheMessage(t *testing.T) {
	status := studioReady(true, nil, []problem{
		{status: conditions.Unknown, reason: reasonPoolIncomplete, message: "rack: wait"},
		{status: conditions.False, reason: reasonNoMatch, message: "desk: nothing"},
	})
	expectCondition(t, []conditions.Condition{status}, conditionReady, conditions.False, reasonNoMatch, "desk: nothing", "rack: wait")
}

// Two entries that select one interface would record it twice, and one
// ResourceClaim can't allocate the device to two requests.
func TestTwoEntriesWithOneSourceAreNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		twice := withDesk(practiceRoom())
		twice.Spec.Sources[1].Source.Selector = rackSelector
		w.api.put(studio.StudiosPath, twice)
		w.run(t)
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionWiringValid, conditions.True, reasonNamesResolved)
		expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonSourceRepeated, `"rack"`, `"desk"`, `"rack-usb"`)
	})
}

// A message as long as the CRD allows is written whole. A longer one
// loses its end, because the API server would refuse the whole status.
func TestALongMessageIsCutAtACharacter(t *testing.T) {
	limit := *loadCRD(t, studiosCRD).Spec.Versions[0].Schema.OpenAPIV3Schema.
		Properties["status"].Properties["conditions"].Items.Schema.Properties["message"].MaxLength
	cases := []struct{ name, message string }{
		{"ASCII", strings.Repeat("a", int(limit)+1)},
		{"a character across the limit", strings.Repeat("a", int(limit)-1) + strings.Repeat("é", 9)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set, _ := setConditions(nil, []conditions.Condition{{Type: conditionReady, Status: conditions.False, Reason: reasonNoMatch, Message: c.message}}, 1)
			got := set[0].Message
			if int64(len(got)) > limit || !utf8.ValidString(got) || !strings.HasPrefix(c.message, got[:1000]) || int64(len(got)) < limit-8 {
				t.Errorf("the message has %d bytes and valid text %v, want at most %d bytes and the start of the original", len(got), utf8.ValidString(got), limit)
			}
		})
	}
}
