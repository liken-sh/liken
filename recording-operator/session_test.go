package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

func secondChorus() []recording.Marker {
	return []recording.Marker{{Time: time.Date(2026, 12, 22, 0, 42, 10, 0, time.UTC), Label: "second chorus"}}
}

// One session from its creation to the archive, with the files that the
// recorder's own tests use.
func TestASessionIsRecordedAndArchived(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t, func(r *recording.Recording) { r.Spec.Markers = secondChorus() })
		r := w.recording(t)
		expect(t, r, conditionCapturing, conditions.False, "Connecting", "Waiting for PipeWire")
		expect(t, r, conditionContinuous, conditions.Unknown, reasonNoAudioYet)
		expect(t, r, conditionArchived, conditions.False, reasonSessionActive)
		expectPhase(t, r, recording.Pending)

		w.say(lineCapturing)
		r = w.recording(t)
		expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio, "4 channels", sourceName)
		expect(t, r, conditionContinuous, conditions.True, reasonNoGaps)
		expectPhase(t, r, recording.Capturing)
		if want := time.Date(2026, 12, 22, 0, 15, 2, 120_000_000, time.UTC); r.Status.StartedAt == nil || !r.Status.StartedAt.Equal(want) {
			t.Errorf("startedAt is %v, want %v", r.Status.StartedAt, want)
		}

		w.say(lineOneGap)
		r = w.recording(t)
		expect(t, r, conditionContinuous, conditions.False, reasonGapsRecorded, "1 gap", "21ms")
		if r.Status.Gaps == nil || *r.Status.Gaps != 1 {
			t.Errorf("gaps is %v, want 1", r.Status.Gaps)
		}

		w.disarm()
		expectPhase(t, w.recording(t), recording.Archiving)
		var want sessionFile
		if err := json.Unmarshal([]byte(readTestdata(t, "session.json")), &want); err != nil {
			t.Fatal(err)
		}
		if got := w.session(t); !reflect.DeepEqual(got, want) {
			t.Errorf("the archive got the session\n%+v, want\n%+v", got, want)
		}

		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		r = w.recording(t)
		expect(t, r, conditionCapturing, conditions.False, reasonDisarmed)
		expect(t, r, conditionContinuous, conditions.False, reasonGapsRecorded, "3 gaps", "3m0.031s")
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified, "4 tracks", "practice-room/2026-12-21-1915", "recordings")
		expectPhase(t, r, recording.Finished)
		if r.Status.Length != "2h3m11s" {
			t.Errorf("length is %q, want 2h3m11s", r.Status.Length)
		}
		if w.api.exists(claimsKind, claimKey) {
			t.Error("the ResourceClaim still exists after the session")
		}
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}
	})
}

// The recorder uses only the uid and the tracks, and refuses a file that
// has an unknown field or no directory.
func TestTheRecorderGetsTheTracksOfTheSnapshot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		started := stored[pod](t, w.api, podsKind, recorderKey)
		file := stored[corev1.ConfigMap](t, w.api, configMapsKind, namespace+"/"+started.Spec.Volumes[0].ConfigMap.Name)
		var got sessionFile
		if err := json.Unmarshal([]byte(file.Data[sessionKey]), &got); err != nil {
			t.Fatal(err)
		}
		want := []sessionTrack{{"kick", 1}, {"overhead-left", 3}, {"overhead-right", 4}, {"vocal", 11}}
		if got.UID != recordingUID || got.Directory == "" || !reflect.DeepEqual(got.Tracks, want) {
			t.Errorf("the recorder got %+v, want the uid, a directory, and the tracks %+v", got, want)
		}
	})
}

// An operator can stop at any moment. The next one continues without a
// second pod or a second Job.
func TestARestartedOperatorContinues(t *testing.T) {
	t.Parallel()
	phases := []struct {
		name string
		// reach brings the session to the moment of the restart.
		reach func(*world, *testing.T)
	}{
		{"while it waits for the Studio", func(w *world, t *testing.T) {
			w.api.remove(studiosKind, namespace+"/"+studioName)
			w.arm(t)
			w.restart(t)
			w.api.put(studiosKind, practiceRoom())
			w.wait(second)
			w.say(lineCapturing)
		}},
		{"while it records", func(w *world, t *testing.T) {
			w.record(t)
			w.restart(t)
		}},
		{"while the recorder stops", func(w *world, t *testing.T) {
			w.record(t)
			w.cluster.lingers[recorderKey] = true
			w.disarm()
			w.restart(t)
			w.api.remove(podsKind, recorderKey)
			w.wait(second)
		}},
		{"while the Job runs", func(w *world, t *testing.T) {
			w.record(t)
			w.disarm()
			w.restart(t)
		}},
		{"after the Job ended", func(w *world, t *testing.T) {
			w.record(t)
			w.disarm()
			w.stop()
			w.cluster.finishJob(archiveKey, archives(t))
			w.run(t)
		}},
	}
	for _, phase := range phases {
		t.Run(phase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				phase.reach(w, t)
				w.disarm()
				if w.recording(t).Status.Phase != recording.Finished {
					w.cluster.finishJob(archiveKey, archives(t))
					w.wait(second)
				}
				w.restart(t)
				r := w.recording(t)
				expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
				expectPhase(t, r, recording.Finished)
				if pods, jobs := w.api.count("create pods "), w.api.count("create jobs "); pods != 1 || jobs != 1 {
					t.Errorf("the operators created %d pods and %d Jobs, want 1 of each", pods, jobs)
				}
			})
		})
	}
}

// A pass that finds nothing new writes nothing, and the recorder's line
// each second is nothing new.
func TestASteadySessionWritesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		before := w.api.count("")
		for seconds := range 30 {
			w.recorders.sayText(fmt.Sprintf(`{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":%d,"sampleRate":48000,"gaps":0,"gapFrames":0}`, 48000*(seconds+2)))
			w.wait(second)
		}
		if got := w.api.count(""); got != before {
			t.Errorf("30 seconds of audio caused %d writes, want none", got-before)
		}
	})
}
