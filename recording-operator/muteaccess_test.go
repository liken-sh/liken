package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestTheOperatorLetsTheKeysMuteThePhoneWithoutLayers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*world)
		words string
	}{
		{"the access is there", func(w *world) {}, ""},
		{"no role", func(w *world) { w.api.remove(clusterRolesKind, muteRole) }, "The key S can't change between the phone and the split song"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
				w.addPhone()
				c.act(w)
				w.offerScreen(t, playingAlong)
				w.startSplitterPod(t, splitterRuns())
				ready, _ := conditions.Find(w.recorder(t).Status.Conditions, conditionPlayAlongReady)
				if ready.Status != conditions.True || !strings.Contains(ready.Message, c.words) || c.words == "" && strings.Contains(ready.Message, "key S") {
					t.Errorf("the condition is %+v, want it True with %q", ready, c.words)
				}
				if c.words != "" {
					return
				}
				if rules := stored[clusterRole](t, w.api, clusterRolesKind, muteRole).Rules; len(rules) != 2 || !slices.Equal(rules[1].ResourceNames, []string{"rack"}) {
					t.Errorf("the role has the rules %+v, want the mixer", rules)
				}
			})
		})
	}
}

func TestAFaultOfAnotherEntryDoesNotStopThePlayback(t *testing.T) {
	t.Parallel()
	fault := func(name string) func(*studio.Studio) {
		return func(s *studio.Studio) {
			s.Spec.Playback = append(s.Spec.Playback, studio.Playback{Name: "laptop", Mixer: "booth", Channels: []int{1, 2}})
			s.Status.Playback = append(s.Status.Playback, studio.PlaybackStatus{Name: "laptop", Sink: "node-1-booth", Node: "node-1", Class: studio.DefaultSinkClass, Selector: "laptop", Channels: []int{1, 2}})
			for index := range s.Status.Playback {
				if s.Status.Playback[index].Name == name {
					s.Status.Playback[index].Selector = ""
				}
			}
			conditions.Set(&s.Status.Conditions, conditions.Condition{Type: studio.ConditionPlaybackReady, Status: conditions.False, ObservedGeneration: 1, Reason: "SinkNotReady", Message: name + ": A claim for the Sink would wait"})
		}
	}
	both := func(r *recording.Recorder) { playingAlong(r); layering(r) }
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.addPhone(fault("laptop"))
		w.offerScreen(t, both)
		if !w.api.exists(deploymentsKind, splitterKey) || !w.api.exists(deploymentsKind, playerKey) {
			t.Error("there is no splitter or no player, although the laptop alone has a fault")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.addPhone(fault("computer"))
		w.offerScreen(t, both)
		expectPlayAlong(t, w.recorder(t), conditions.False, reasonPlaybackNotReady, "computer: A claim for the Sink would wait")
		expectLayers(t, w.recorder(t), conditions.False, reasonPlaybackNotReady, "computer: A claim for the Sink would wait")
	})
}
