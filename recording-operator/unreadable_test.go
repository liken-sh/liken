package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// unreadable returns a Recording that is older than every other one, and
// that has a marker the operator can't read.
func unreadable(armed bool) object {
	r := clone(tuesdayPractice(func(r *recording.Recording) {
		r.Metadata.Name, r.Metadata.Namespace, r.Metadata.UID = "choir", "church", "older"
		r.Spec.Armed = &armed
		r.Status.Snapshot = &recording.Snapshot{Source: sourceName}
	}))
	r["spec"].(object)["markers"] = []any{object{"time": "2026-12-21t19:42:10z", "label": "x"}}
	return r
}

func TestAnUnreadableRecordingStopsNoOther(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.api.put(recordingsKind, unreadable(false))
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.wait(24 * time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)

		var posted []string
		for _, event := range w.api.recorded.List() {
			if event.Reason == eventUnreadable {
				posted = append(posted, event.Type+" "+event.InvolvedObject.Namespace+"/"+event.InvolvedObject.Name)
			}
		}
		if len(posted) != 1 || posted[0] != "Warning church/choir" {
			t.Errorf("the Events are %v, want one for the Recording that can't be read", posted)
		}
	})
}

// An edit that the operator can't read doesn't end a session, so the
// interface still belongs to it.
func TestAnUnreadableRecordingKeepsItsInterface(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		armed  bool
		reason string
	}{
		{"armed", true, reasonSourceHeldByRecording},
		{"disarmed", false, reasonSavingAudio},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(recordingsKind, unreadable(c.armed))
				w.record(t)
				got, _ := conditions.Find(w.recording(t).Status.Conditions, conditionCapturing)
				if got.Reason != c.reason {
					t.Errorf("Capturing has the reason %s, want %s", got.Reason, c.reason)
				}
			})
		})
	}
}
