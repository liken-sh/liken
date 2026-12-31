package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	podsKey       = recordingKey + "-pods"
	podsClaimKey  = recordingKey + "-pods-midi"
	podsDirectory = "practice-room/2026-12-21-1915/pods"

	lineNotes     = `{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":96000,"sampleRate":48000,"gaps":1,"gapFrames":144000,"notes":{"click":{"capturing":true,"count":4,"lost":0},"drums":{"capturing":true,"count":12,"lost":0}}}`
	lineNotesLost = `{"capturing":true,"frames":96000,"sampleRate":48000,"gaps":1,"gapFrames":144000,"notes":{"click":{"capturing":true,"count":4,"lost":0},"drums":{"capturing":true,"count":12,"lost":1}}}`
	lineNoDevice  = `{"capturing":true,"frames":96000,"sampleRate":48000,"gaps":1,"gapFrames":144000,"notes":{"click":{"capturing":true,"count":4,"lost":0},"drums":{"capturing":false,"reason":"PortMissing","message":"the device of the port notes is gone","count":0,"lost":0}}}`
)

// play adds a Sequencer whose port exists.
func (w *world) play(name string, changes ...func(object)) {
	drums := object{
		"metadata": object{"name": name, "namespace": namespace},
		"spec":     object{"image": "example.com/" + name, "clock": clockName, "plays": object{"synthesizer": "jv-2080", "channel": 10}},
		"status":   object{"node": "node-1", "port": "node-1-sequencer-music-" + name + "-5f3a91c2-source"},
	}
	for _, change := range changes {
		change(drums)
	}
	w.api.change(func(*fakeAPI) { w.cluster.ports[sequencerSelector(namespace, name)] = true })
	w.api.put(sequencersKind, drums)
	w.wait(second)
}

// recordPods lets a session capture audio in a room with a clock and two
// Sequencers.
func (w *world) recordPods(t *testing.T, changes ...func(*recording.Recording)) {
	t.Helper()
	w.conduct(t)
	w.play("drums")
	w.play("click")
	w.press(append([]func(*recording.Recording){followingAClock}, changes...)...)
}

// press starts a session in a room whose operator already runs, and lets it capture
// audio.
func (w *world) press(changes ...func(*recording.Recording)) {
	w.api.put(recordingsKind, tuesdayPractice(changes...))
	w.wait(second)
	w.say(lineCapturing)
	w.wait(second)
}

func (w *world) podsSay(line string) {
	w.recorders.change(func() { w.recorders.pods = line })
	w.wait(second)
}

func archivesPods(t *testing.T) jobRun {
	t.Helper()
	var report map[string]any
	if err := json.Unmarshal([]byte(archives(t).message), &report); err != nil {
		t.Fatalf("decoding the recorder's example: %v", err)
	}
	report["directory"], report["archived"] = podsDirectory, []string{"click.mid", "drums.mid", "session.yaml"}
	report["notes"] = []any{object{"instrument": "click", "count": 80, "lost": 0}, object{"instrument": "drums", "count": 812, "lost": 0}}
	message, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("encoding the report: %v", err)
	}
	return jobRun{message: string(message)}
}

func TestASessionSavesTheNotesOfItsSequencers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		session := stored[pod](t, w.api, podsKind, recorderKey)
		if got := claimedRequests(&session); len(got) != 0 {
			t.Errorf("the session's recorder claims %q, want no port of a sequencer", got)
		}
		pod := stored[pod](t, w.api, podsKind, podsKey)
		conductor := conductorClaims(new(w.recorder(t)), conductorWish{sinkWish: sinkWish{"audio-sink", sinkSelector}, clock: clockName})
		if got, want := claimNames(pod.Spec), []string{conductor[0], recordingName + "-pods-midi"}; !slices.Equal(got, want) {
			t.Errorf("the pod has the claims %q, want %q", got, want)
		}
		if got := claimedRequests(&pod); !slices.Equal(got, []string{"click", "drums"}) {
			t.Errorf("the pod claims the ports %q, want one for each Sequencer", got)
		}
		w.podsSay(lineNotes)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.True, reasonSavingSequencers, "click, drums")
		expectNothingPruned(t, clone(w.recording(t)))

		w.cluster.runs = []jobRun{archives(t), archivesPods(t)}
		w.disarm()
		w.expectSessionArchived(t)
		r := w.recording(t)
		expect(t, r, conditionPodsCaptured, conditions.True, reasonFilesVerified, "click.mid with 80 notes, drums.mid with 812 notes are in "+podsDirectory)
		expectNothingPruned(t, clone(r))
		for _, key := range []string{recorderKey, podsKey} {
			if w.api.exists(podsKind, key) {
				t.Errorf("the pod %s still exists", key)
			}
		}
		if w.api.exists(claimsKind, podsClaimKey) {
			t.Error("the claim for the ports still exists")
		}
	})
}

// The recorder reads this file, and its own example is the same one.
func TestTheSessionFileOfThePods(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		w.podsSay(lineNotes)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		got, want := w.session(t), sessionFile{}
		if err := json.Unmarshal([]byte(readTestdata(t, "session-pods.json")), &want); err != nil {
			t.Fatalf("decoding the recorder's example: %v", err)
		}
		want.Groups, want.Markers = []recording.Group{}, []recording.Marker{}
		for index := range want.Instruments {
			want.Instruments[index].Parts = []recording.Part{}
		}
		if got, want := fmt.Sprintf("%+v", clone(got)), fmt.Sprintf("%+v", clone(want)); got != want {
			t.Errorf("the file is\n%s\nwant\n%s", got, want)
		}
	})
}

// None of this reaches the session: it saves its audio, and the archive gets it.
func TestNoFaultOfTheSequencersReachesTheSession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		fault  func(*world)
		status conditions.Status
		reason string
	}{
		{"the Sink never appears", func(w *world) { w.podsSay(w.recorders.lines[lineConnecting]) }, conditions.False, "Connecting"},
		{"the Sink goes", func(w *world) { w.podsSay(w.recorders.lines[lineSignalLost]) }, conditions.False, "SignalLost"},
		{"the port of the drums is gone", func(w *world) { w.podsSay(lineNoDevice) }, conditions.False, "PortMissing"},
		{"a cable overflows", func(w *world) { w.podsSay(lineNotesLost) }, conditions.False, reasonNotesLost},
		{"the kubelet ends its pod", func(w *world) {
			w.api.edit(podsKind, podsKey, func(p object) {
				p["status"] = object{"phase": "Failed", "reason": "Evicted", "message": "The node was low on resource: memory."}
			})
			w.wait(second)
		}, conditions.False, reasonRecorderEnded},
		{"the Sequencers are deleted", func(w *world) {
			w.podsSay(lineNotes)
			w.api.remove(sequencersKind, namespace+"/drums")
			w.api.remove(sequencersKind, namespace+"/click")
			w.wait(second)
		}, conditions.True, reasonSavingSequencers},
		{"the Recorder loses its clock", func(w *world) {
			w.podsSay(lineNotes)
			w.setRecorder(func(spec object) { delete(spec, "clock") })
			w.wait(second)
		}, conditions.False, reasonConductorNotReady},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordPods(t)
				before := w.recording(t)
				c.fault(w)
				r := w.recording(t)
				expect(t, r, conditionPodsCaptured, c.status, c.reason)
				for _, kind := range []string{conditionCapturing, conditionContinuous, conditionArchived} {
					was, _ := conditions.Find(before.Status.Conditions, kind)
					if now, _ := conditions.Find(r.Status.Conditions, kind); now != was {
						t.Errorf("%s changed to %+v", kind, now)
					}
				}
				w.cluster.runs = []jobRun{archives(t)}
				w.disarm()
				w.expectSessionArchived(t)
			})
		})
	}
}

// Without a free cable, the kubelet can't prepare the claim for the ports. The
// session has no such claim.
func TestASessionStartsWithoutAFreeCable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		w.play("drums")
		w.cluster.unprepared = true
		w.press(followingAClock)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		w.wait(midiPatience + second)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.False, reasonPortsNotReady, "no virtual cable is free")
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)

		// The kubelet found one.
		w.api.edit(podsKind, podsKey, func(p object) { p["status"] = running(addressOf(podsKey)) })
		w.podsSay(strings.ReplaceAll(lineNotes, `"click":{"capturing":true,"count":4,"lost":0},`, ""))
		expect(t, w.recording(t), conditionPodsCaptured, conditions.True, reasonSavingSequencers, "drums")
	})
}

// freeCables publishes how many virtual cables midi-operator has for programs. An
// instrument can get more of them, and has every attribute too.
func (w *world) freeCables(count int) {
	w.api.put(slicesKind, object{"metadata": object{"name": "node-1-midi.liken.sh"}, "spec": object{
		"driver": "midi.liken.sh", "nodeName": "node-1", "pool": object{"name": "node-1"},
		"devices": []any{
			object{"name": "desk", "attributes": object{"sequencer": object{"string": ""}, "freeCables": object{"int": 9}}},
			object{"name": "drums", "attributes": object{"sequencer": object{"string": "drums"}, "freeCables": object{"int": count}}},
		},
	}})
}

func starts(node string) func(object) { return doesntPlay(node, sequencerStarting) }

func onAnotherClock(s object) { s["spec"].(object)["clock"] = "another" }

func hearsKeys(s object) {
	s["spec"].(object)["hears"] = []any{object{"name": "chords", "selector": keysSelector}}
}

// The listener of the live view gives its cables back at the start of a session. A kubelet
// that finds none for the recorder of the notes tries again only after 10 seconds or more.
func TestTheNotesWaitForTheCablesOfTheListener(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		arrange func(w *world)
		waits   bool
	}{
		"the machine has too few": {func(w *world) { w.freeCables(1) }, true},
		"the machine has enough":  {func(w *world) { w.freeCables(2) }, false},
		// The session saves the notes of the bass too.
		"a program starts and takes one":      {func(w *world) { w.freeCables(3); w.play("bass", starts("node-1")) }, true},
		"there is one for that program too":   {func(w *world) { w.freeCables(4); w.play("bass", starts("node-1")) }, false},
		"that program hears a keyboard":       {func(w *world) { w.freeCables(4); w.play("bass", starts("node-1"), hearsKeys) }, true},
		"a program of another clock starts":   {func(w *world) { w.freeCables(2); w.play("bass", starts("node-1"), onAnotherClock) }, true},
		"a program starts on another machine": {func(w *world) { w.freeCables(2); w.play("bass", starts("node-2"), onAnotherClock) }, false},
		"nobody knows how many":               {func(*world) {}, false},
		"midi-operator has no cables": {func(w *world) {
			w.api.put(slicesKind, object{"metadata": object{"name": "node-1-midi.liken.sh"}, "spec": object{"driver": "midi.liken.sh", "nodeName": "node-1", "devices": []any{}}})
		}, false},
		"the operator can't ask":     {func(w *world) { w.freeCables(1); w.api.change(func(a *fakeAPI) { a.forbidden[slicesKind] = true }) }, false},
		"the listener's pod is gone": {func(w *world) { w.freeCables(1); w.api.remove(podsKind, bandListenerKey+"-0") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.listenToBand(t)
				c.arrange(w)
				w.press(followingAClock)
				if waits := !w.api.exists(podsKind, podsKey); waits != c.waits {
					t.Fatalf("the pod waits: %v, want %v", waits, c.waits)
				}
			})
		})
	}
}

func TestTheNotesStartWhenTheListenerIsGone(t *testing.T) {
	t.Parallel()
	for name, happens := range map[string]func(w *world){
		"its pod ends":       func(w *world) { w.api.remove(podsKind, bandListenerKey+"-0"); w.wait(time.Millisecond) },
		"its pod never ends": func(w *world) { w.wait(cablePatience) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.listenToBand(t)
				w.freeCables(0)
				w.press(followingAClock)
				if w.api.exists(podsKind, podsKey) || w.api.exists(claimsKind, podsClaimKey) {
					t.Error("the recorder of the notes asks for cables that the listener still has")
				}
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
				expect(t, w.recording(t), conditionPodsCaptured, conditions.Unknown, reasonSequencersPending, "virtual cables")
				happens(w)
				if !w.api.exists(podsKind, podsKey) {
					t.Error("the recorder of the notes doesn't start")
				}
			})
		})
	}
}

func TestTheRecorderOfTheSequencersWaitsForOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		w.play("other-clock", func(s object) { s["spec"].(object)["clock"] = "another" })
		w.play("no-port", func(s object) { delete(s["status"].(object), "port") })
		w.play("next-door", func(s object) { s["metadata"].(object)["namespace"] = "elsewhere" })
		w.press(followingAClock)
		w.wait(time.Minute)
		r := w.recording(t)
		if _, found := conditions.Find(r.Status.Conditions, conditionPodsCaptured); found || w.api.exists(podsKind, podsKey) {
			t.Errorf("the session listens to %q, want nobody", r.Status.Pods.Sequencers)
		}
		w.play("drums")
		w.podsSay(lineNotes)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.True, reasonSavingSequencers, "drums")

		// A pod can't get another claim, so this one isn't saved.
		w.play("click")
		if got := w.recording(t).Status.Pods.Sequencers; !slices.Equal(got, []string{"drums"}) {
			t.Errorf("the session listens to %q, want the drums alone", got)
		}
	})
}

func TestASessionWithoutAClockListensToNoSequencer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		w.play("drums")
		w.press()
		w.wait(time.Minute)
		if r := w.recording(t); len(r.Status.Pods.Sequencers) != 0 || w.api.exists(podsKind, podsKey) {
			t.Errorf("the session listens to %q, want nobody", r.Status.Pods.Sequencers)
		}
	})
}

// Each set of files has its own Jobs, so one that fails doesn't hold up the other.
func TestTheSongAndTheNotesAreArchivedApart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		w.podsSay(lineNotes)
		w.cluster.lingers[podsKey] = true
		w.cluster.runs = []jobRun{archives(t), conflicts(t)}
		w.disarm()
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.False, reasonRecorderStopping, recordingName+"-pods")
		w.api.remove(podsKind, podsKey)
		w.wait(second)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.False, "NameConflict")
		w.cluster.runs = []jobRun{archivesPods(t)}
		w.annotate(annotationRetryArchive, "true")
		expect(t, w.recording(t), conditionPodsCaptured, conditions.True, reasonFilesVerified)
	})
}

func TestADiscardDeletesTheNotesOfTheSequencersToo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		w.podsSay(lineNotes)
		w.cluster.runs = []jobRun{{}, {}}
		w.annotate(annotationDiscardAudio, "true")
		w.delete()
		w.gone(t)
		if got, want := w.discarded(t), []string{recordingUID, recordingUID + "-pods"}; !slices.Equal(got, want) {
			t.Errorf("the Jobs deleted %q, want %q", got, want)
		}
	})
}

// The notes must never take the place of the clock that somebody plays to.
func TestTheRecorderOfTheNotesTakesNobodysPlace(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		notes, conductor := stored[pod](t, w.api, podsKind, podsKey), stored[pod](t, w.api, podsKind, conductorKey+"-0")
		if notes.Spec.PriorityClassName != conductor.Spec.PriorityClassName {
			t.Errorf("the pod has the priority class %q, want the conductor's, %q", notes.Spec.PriorityClassName, conductor.Spec.PriorityClassName)
		}
	})
}

// An older operator ended a session, and this version runs again. The older one
// wrote a status without the fields that it doesn't know.
func TestThePodOfTheNotesGoesAfterAnOlderOperatorEndedTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordPods(t)
		w.podsSay(lineNotes)
		w.stop()
		w.api.edit(recordingsKind, recordingKey, func(r object) {
			r["spec"].(object)["armed"] = false
			delete(r["status"].(object), "pods")
		})
		w.cluster.runs = []jobRun{archives(t)}
		w.run(t)
		w.wait(time.Minute)
		w.expectSessionArchived(t)
		if w.api.exists(podsKind, podsKey) || w.api.exists(claimsKind, podsClaimKey) {
			t.Errorf("of the notes there are the pod: %v, and the claim for the ports: %v, want neither", w.api.exists(podsKind, podsKey), w.api.exists(claimsKind, podsClaimKey))
		}
		expect(t, w.recording(t), conditionPodsCaptured, conditions.False, reasonStatusLost, "still in the outbox")
	})
}

// The recorder of the notes always starts after the session, so one gap at the start is
// no loss.
func TestTheTimeWithoutAListenerInTheNotesOfTheSequencers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		gaps   int
		frames int64
		want   string
	}{
		{"none", 0, 0, "in the claim recordings"},
		{"only the start", 1, 105_600, "in the claim recordings. Their recorder started 2.2s after the session, so the files begin without notes"},
		{"a loss too", 2, 129_600, "in the claim recordings. Nothing listened to the sequencers for 2.7s in 2 gaps, and the first one is from before their recorder started"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := tuesdayPractice()

			got := podNotes{}.archived(&r, &archiveReport{SampleRate: 48_000, Gaps: c.gaps, GapFrames: c.frames,
				Notes: []archivedNotes{{Instrument: "click", Count: 80}}})
			if got.Status != conditions.True || !strings.HasSuffix(got.Message, c.want) {
				t.Errorf("the condition is %s with %q, want True with %q at the end", got.Status, got.Message, c.want)
			}
		})
	}
}
