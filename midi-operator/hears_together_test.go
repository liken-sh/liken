package main

// Two Sequencers that hear each other. Each of them starts, leaves, and comes
// back on its own, and the other one plays on.

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// declarePlayer declares a Sequencer that hears another one.
func (w *world) declarePlayer(name string, channel int, partner string) {
	w.api.put(sequencersIn, name, sequencerObject{
		Metadata: metadata{Name: name, Namespace: "studio"},
		Spec: sequencerSpec{Image: name + ":1", Clock: "band", Plays: plays{Synthesizer: rack, Channel: channel},
			Hears: []hears{{Name: "partner", Selector: `device.attributes["midi.liken.sh"].sequencer == "` + partner + `"`}}},
	})
	settle()
}

// removePlayer deletes a Sequencer, and does what the garbage collector and the
// kubelet do after that.
func (w *world) removePlayer(t *testing.T, name string) {
	t.Helper()
	w.api.remove(sequencersIn, name)
	claim := w.schedule(t, name)
	w.api.remove(podsIn, name)
	w.unprepare(t, claim)
	w.api.remove(claimsPath, name)
	settle()
}

// alone returns the world of cast with one player, which is on 44:0 and hears
// 45:0. The next one is on 46:0 and hears 47:0.
func alone(t *testing.T, name string, channel int, partner string) *world {
	t.Helper()
	w := newWorld(t)
	w.router.addCables(t, 5, 4)
	w.router.addCables(t, 7, 4)
	w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
	w.declareRack(nil)
	w.startMatcher(t)
	w.startNode(t, stage, w.router)
	w.declarePlayer(name, channel, partner)
	w.runPod(t, name)
	return w
}

// duo returns the drums and the bass, which play and hear each other.
func duo(t *testing.T) *world {
	t.Helper()
	w := alone(t, "drums", 10, "bass")
	w.declarePlayer("bass", 2, "drums")
	w.runPod(t, "bass")
	w.expectConnected(t, together...)
	w.router.take()
	return w
}

// The first two are what the synthesizer plays, and the others are what each
// player hears of its partner.
var together = []string{"44:0 24:0", "44:0 47:0", "46:0 24:0", "46:0 45:0"}

func TestTwoSequencersHearEachOtherInEitherOrder(t *testing.T) {
	type player struct {
		name    string
		channel int
	}
	drums, bass := player{"drums", 10}, player{"bass", 2}
	for _, c := range []struct{ first, second player }{{drums, bass}, {bass, drums}} {
		t.Run(c.first.name+" first", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := alone(t, c.first.name, c.first.channel, c.second.name)
				w.expectHearing(t, c.first.name, conditions.False, reasonNoMatch, "spec.hears[partner].selector")
				w.expectConnected(t, "44:0 24:0")
				pod, claim := w.pod(t, c.first.name).UID, w.uidOf(c.first.name)
				w.declarePlayer(c.second.name, c.second.channel, c.first.name)
				w.runPod(t, c.second.name)
				w.expectConnected(t, together...)
				w.expectHearing(t, c.first.name, conditions.True, reasonPortsFound, sequencerPort(stage, "studio", c.second.name)+" as partner")
				w.expectHearing(t, c.second.name, conditions.True, reasonPortsFound, sequencerPort(stage, "studio", c.first.name)+" as partner")
				if w.pod(t, c.first.name).UID != pod || w.uidOf(c.first.name) != claim {
					t.Error("the first one has another pod or another claim since the second one plays")
				}
			})
		})
	}
}

func TestAPartnerLeavesAndComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := duo(t)
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		w.removePlayer(t, "bass")
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectHearing(t, "drums", conditions.False, reasonNoMatch)
		w.expectConnected(t, "44:0 24:0")
		if done := w.router.take(); !slices.Contains(done, "silence 45:0 [2]") {
			t.Errorf("the operator did %q, want the end of the bass's notes for the drums", done)
		}
		w.declarePlayer("bass", 2, "drums")
		w.runPod(t, "bass")
		w.expectConnected(t, together...)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound)
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the drums have another pod or another claim")
		}
	})
}

// A new image replaces the pod of the bass, and nothing of the drums.
func TestAPartnerGetsAnotherPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := duo(t)
		pod, before := w.pod(t, "drums").UID, w.pod(t, "bass").UID
		next := stored[sequencerObject](t, w.api, sequencersIn, "bass")
		next.Spec.Image = "bass:2"
		w.api.put(sequencersIn, "bass", next)
		settle()
		w.runPod(t, "bass")
		if w.pod(t, "drums").UID != pod || w.pod(t, "bass").UID == before {
			t.Error("the change replaced the pod of the drums, or kept the one of the bass")
		}
		w.expectConnected(t, together...)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound)
	})
}

// A recorder that claimed the port of the drums keeps hearing them. The bass
// would play to drums that nobody else hears.
func TestAMutedSequencerIsSilentForItsListenerAndNotForARecorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := duo(t)
		w.router.addCables(t, 8, 4)
		settle()
		w.mustPrepare(t, w.allocate("recorder", "drums="+drumsDevice()))
		recorded := "44:0 48:0"
		w.expectConnected(t, "44:0 24:0", "44:0 47:0", recorded, "46:0 24:0", "46:0 45:0")
		w.router.take()
		w.respec(t, func(s *sequencerSpec) { s.Muted = true })
		w.expectConnected(t, recorded, "46:0 24:0", "46:0 45:0")
		expectSame(t, "what the mute did", slices.Sorted(slices.Values(w.router.take())),
			[]string{"disconnect 44:0 24:0", "disconnect 44:0 47:0", "silence 24:0 [10]", "silence 47:0 [10]"})
		w.expectHearing(t, "bass", conditions.True, reasonPortsFound)
		w.respec(t, func(s *sequencerSpec) { s.Muted = false })
		expectSame(t, "what the end of the mute did", slices.Sorted(slices.Values(w.router.take())), []string{"connect 44:0 24:0", "connect 44:0 47:0"})
	})
}

// The next pod of the operator finds the cables as they are. It ends no note of
// a muted one again, because the last pod did.
func TestARestartOfTheOperatorChangesNothingBetweenTwoSequencers(t *testing.T) {
	for _, muted := range []bool{false, true} {
		t.Run(map[bool]string{false: "both play", true: "one is muted"}[muted], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.router.addCables(t, 5, 4)
				w.router.addCables(t, 7, 4)
				w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
				w.declareRack(nil)
				w.startMatcher(t)
				stop := w.startNode(t, stage, w.router)
				w.declarePlayer("drums", 10, "bass")
				w.runPod(t, "drums")
				w.declarePlayer("bass", 2, "drums")
				w.runPod(t, "bass")
				w.respec(t, func(s *sequencerSpec) { s.Muted = muted })
				before := w.router.connected()
				stop()
				w.router.take()
				w.startNode(t, stage, w.router)
				settle()
				w.expectConnected(t, before...)
				w.expectDone(t)
			})
		})
	}
}

// Nobody knows which ports count while the clock has no machine.
func TestHearingIsUnknownWithoutAClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(_ *world, s *sequencerSpec) { s.Clock = "other" })
		w.expectReady(t, conditions.False, reasonClockNotFound)
		w.expectHearing(t, "drums", conditions.Unknown, reasonClockNotFound, `"other"`)
		w.respec(t, func(s *sequencerSpec) { s.Hears = nil })
		if got, there := conditions.Find(w.sequencer(t).Status.Conditions, conditionHearing); there {
			t.Errorf("Hearing is %+v, want none for a Sequencer that hears only its clock", got)
		}
	})
}

func TestHearingNamesTheMachineThatIsNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(w *world, _ *sequencerSpec) {
			w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: stage}})
		})
		w.runPod(t, "drums")
		w.setReady(stage, false)
		time.Sleep(time.Minute)
		settle()
		w.expectHearing(t, "drums", conditions.False, reasonNodeNotReady, "spec.hears[chords]", stage)
		if got := w.sequencer(t).Status.Hears; !slices.Equal(got, []heardPort{{Name: "chords", Port: keysPort}}) {
			t.Errorf("status.hears is %+v, want the port that the program hears", got)
		}
	})
}
