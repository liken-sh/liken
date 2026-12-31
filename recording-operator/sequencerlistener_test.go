package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const bandListenerKey = practiceKey + "-sequencer-listener"

func (w *world) startSequencerListener(t *testing.T) {
	t.Helper()
	if !w.api.exists(deploymentsKind, bandListenerKey) {
		t.Errorf("nothing listens to the Sequencers: there is no Deployment %s", bandListenerKey)
		return
	}
	w.startPod(t, bandListenerKey, recorderContainer)
	w.wait(second)
}

// listenToBand has drums and a click on the clock band, and a keyboard with pads. Both
// listeners run.
func (w *world) listenToBand(t *testing.T) {
	t.Helper()
	w.allowLive()
	w.conduct(t, showing(false, true), func(r *recording.Recorder) { r.Spec.Pads = &recording.Pads{Port: "pads", Channel: padChannel} })
	w.addPhone(withSynth, addPads("node-1"))
	w.api.change(func(*fakeAPI) {
		w.cluster.ports[keysSelector], w.cluster.ports[outSelector], w.cluster.ports["pads"] = true, true, true
	})
	w.play("drums")
	w.play("click")
	w.startListenerPod(t)
	w.startSequencerListener(t)
}

// expectBand checks which claim the pod of the second listener has, whom it listens to,
// and which claims are its own.
func (w *world) expectBand(t *testing.T, listens []string, claim string) {
	t.Helper()
	template := stored[deployment](t, w.api, deploymentsKind, bandListenerKey).Spec.Template.Spec
	if got := claimNames(template); len(got) != 1 || !strings.HasPrefix(got[0], claim) {
		t.Errorf("the pod has the claims %q, want %s", got, claim)
	}
	if own := w.claimsFor(t, componentSequencerListener); len(own) > 0 && own[0].Name != claimNames(template)[0] || len(own) > 1 {
		t.Errorf("the listener still holds the cables of %+v", own)
	}
	held := w.recorder(t).Status.SequencerListener
	if held == nil || !slices.Equal(held.Sequencers, listens) || held.Address == "" {
		t.Errorf("the status has the listener %+v, want one for %q", held, listens)
	}
}

func (w *world) expectNoBand(t *testing.T, because string) {
	t.Helper()
	if held := w.recorder(t).Status.SequencerListener; held != nil || w.api.exists(deploymentsKind, bandListenerKey) || len(w.claimsFor(t, componentSequencerListener)) != 0 {
		t.Errorf("%s, and the listener %+v or its cables are still there", because, held)
	}
}

func TestTheListenerOfTheSequencers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		w.expectBand(t, []string{"click", "drums"}, recorderName+"-sequencer-listener-")
		r := w.recorder(t)
		expectLive(t, r, conditions.True, reasonLiveReady)
		expectNothingPruned(t, clone(r))
		pod := stored[deployment](t, w.api, deploymentsKind, bandListenerKey).Spec.Template.Spec
		if got := pod.Containers[0].Env[0].Value; got != "click=MIDI_DEVICE_CLICK,drums=MIDI_DEVICE_DRUMS" {
			t.Errorf("the container listens to %s", got)
		}
		if pod.PriorityClassName != conductorPriority {
			t.Errorf("the pod has the priority %q. It could take the place of a Sequencer", pod.PriorityClassName)
		}
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "live") })
		w.wait(second)
		w.expectNoBand(t, "nobody asks for notes")
	})
}

// A program with the same name can have another port.
func TestANewSequencerWithAnOldNameIsHeard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		before := w.claimsFor(t, componentSequencerListener)
		w.play("drums", func(s object) { s["status"].(object)["port"] = "node-1-sequencer-music-drums-aaaa1111-source" })
		if after := w.claimsFor(t, componentSequencerListener); len(after) != 1 || after[0].Name == before[0].Name {
			t.Errorf("the listener has the claims %+v, want another one than %s", after, before[0].Name)
		}
	})
}

// The recorder of the notes needs the same number of cables, and often there aren't
// enough for both.
func TestASessionAndTheLiveViewShareTheCables(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		w.api.put(recordingsKind, tuesdayPractice(followingAClock))
		w.wait(second)
		if w.api.exists(podsKind, podsKey) {
			t.Fatal("the recorder of the notes runs already")
		}
		w.expectNoBand(t, "a session starts and needs the cables")
		expectLive(t, w.recorder(t), conditions.True, reasonLiveReady)

		w.say(lineCapturing)
		w.wait(second)
		w.startSequencerListener(t)
		w.expectBand(t, []string{"click", "drums"}, recordingName+"-pods-midi")
		w.podsSay(lineNotes)
		w.play("bass")
		w.expectBand(t, []string{"click", "drums"}, recordingName+"-pods-midi")

		w.cluster.runs = []jobRun{archives(t), archivesPods(t)}
		w.disarm()
		w.expectSessionArchived(t)
		if w.api.exists(claimsKind, podsClaimKey) {
			t.Error("the claim of the session still exists")
		}
		w.startSequencerListener(t)
		w.expectBand(t, []string{"bass", "click", "drums"}, recorderName+"-sequencer-listener-")
	})
}

// doesntPlay has a Sequencer whose program doesn't play, as midi-operator says it.
func doesntPlay(node, reason string) func(object) {
	return func(s object) {
		status := s["status"].(object)
		status["node"], status["conditions"] = node, []any{object{"type": "Ready", "status": "False", "reason": reason, "message": "The program doesn't play"}}
	}
}

// Whoever makes the music goes first.
func TestTheListenerLeavesTheCablesToTheMusic(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		w.play("bass")
		w.play("strings", doesntPlay("node-2", "NoFreeCable"), func(s object) { s["spec"].(object)["clock"] = "another" })
		w.startSequencerListener(t)
		w.expectBand(t, []string{"bass", "click", "drums"}, recorderName+"-sequencer-listener-")
		w.play("bass", doesntPlay("node-1", "NoFreeCable"))
		w.expectNoBand(t, "a Sequencer has no cable")
		expectLive(t, w.recorder(t), conditions.False, reasonNoFreeCable, namespace+"/bass")
		// midi-operator says this as soon as a cable is free, and the kubelet tries the pod
		// again some seconds later.
		w.play("bass", doesntPlay("node-1", "Starting"))
		w.wait(10 * time.Minute)
		w.expectNoBand(t, "the bass hasn't taken its cable yet")
		expectLive(t, w.recorder(t), conditions.False, reasonSequencerStarting, "bass, click, drums", namespace+"/bass")
		expectPads(t, w.recorder(t), conditions.True, reasonPadsReady)
		w.play("bass")
		w.startSequencerListener(t)
		w.expectBand(t, []string{"bass", "click", "drums"}, recorderName+"-sequencer-listener-")

		w.api.remove(podsKind, conductorKey+"-0")
		w.wait(second)
		w.expectNoBand(t, "the conductor starts again")
	})
}

// A program that starts takes its cable first. The listener that runs has its own already.
func TestTheListenerStaysWhileASequencerStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		w.play("click", doesntPlay("node-1", "Starting"))
		w.play("strings", doesntPlay("node-1", "Starting"), func(s object) { s["spec"].(object)["clock"] = "another" })
		w.expectBand(t, []string{"click", "drums"}, recorderName+"-sequencer-listener-")
		expectLive(t, w.recorder(t), conditions.True, reasonLiveReady)

		w.play("bass", doesntPlay("node-1", "Starting"))
		w.expectBand(t, []string{"click", "drums"}, recorderName+"-sequencer-listener-")
		expectLive(t, w.recorder(t), conditions.False, reasonSequencerStarting, "the notes of bass")

		w.api.remove(sequencersKind, namespace+"/strings")
		w.play("click")
		w.play("bass")
		w.startSequencerListener(t)
		w.expectBand(t, []string{"bass", "click", "drums"}, recorderName+"-sequencer-listener-")
		expectLive(t, w.recorder(t), conditions.True, reasonLiveReady)
	})
}

// Two sessions can be active with one clock, and only the first one has the ports.
func TestTheListenerUsesTheClaimOfTheSessionThatSaves(t *testing.T) {
	t.Parallel()
	for _, other := range []string{"a-first", "z-last"} {
		t.Run(other, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.listenToBand(t)
				w.press(followingAClock)
				w.startSequencerListener(t)
				w.api.put(recordingsKind, tuesdayPractice(followingAClock, func(r *recording.Recording) { r.Metadata.Name, r.Metadata.UID = other, "another-uid" }))
				w.wait(second)
				w.expectBand(t, []string{"click", "drums"}, recordingName+"-pods-midi")
			})
		})
	}
}

func TestNoFaultOfTheSequencersReachesThePads(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		before := stored[deployment](t, w.api, deploymentsKind, listenerKey)
		w.api.edit(podsKind, bandListenerKey+"-0", func(p object) {
			p["status"] = object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "0/1 nodes are available: 1 cannot allocate all claims."}}}
		})
		w.wait(placeLimit + second)
		r := w.recorder(t)
		expectLive(t, r, conditions.False, reasonUnschedulable, "no notes of the Sequencers", "cannot allocate all claims")
		expectPads(t, r, conditions.True, reasonPadsReady)
		if r.Status.ListenerAddress == "" || r.Status.SequencerListener != nil {
			t.Errorf("the status is %+v, want only the listener of the keyboards", r.Status)
		}
		if after := stored[deployment](t, w.api, deploymentsKind, listenerKey); after.ResourceVersion != before.ResourceVersion {
			t.Error("the listener with the pads was replaced")
		}
	})
}

// The pads are on the listener of the keyboards, and somebody plays with them.
func TestASequencerThatComesOrGoesLeavesThePadsAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		before := stored[deployment](t, w.api, deploymentsKind, listenerKey)
		w.play("bass")
		w.startSequencerListener(t)
		w.expectBand(t, []string{"bass", "click", "drums"}, recorderName+"-sequencer-listener-")
		w.api.remove(sequencersKind, namespace+"/bass")
		w.wait(second)
		if after := stored[deployment](t, w.api, deploymentsKind, listenerKey); after.ResourceVersion != before.ResourceVersion {
			t.Errorf("the listener with the pads was replaced: %+v", after.Spec.Template)
		}
	})
}
