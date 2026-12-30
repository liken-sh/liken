package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// The Job writes the markers that the spec had when it started, so taking
// an edit back needs another Job.
func TestAMarkerThatIsTakenBackWhileTheJobRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.setMarkers("intro")
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.setMarkers("intro", "wrong")
		w.setMarkers("intro")
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonMarkersChanged)

		w.cluster.runs = []jobRun{archives(t)}
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(time.Minute)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
		if got := w.archivedMarkers(t); !slices.Equal(got, []string{"intro"}) {
			t.Errorf("session.yaml has the markers %v, want the ones of the spec", got)
		}
	})
}

// The archive has no session.yaml for a session without audio, and its
// directory in the outbox is gone after the first Job. Another Job would
// report Missing.
func TestAMarkerOnASessionWithoutAudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.cluster.runs = []jobRun{recordsNothing(t), outboxIsAbsent()}
		w.disarm()
		w.setMarkers("oops")
		w.wait(time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonNothingRecorded)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}
		w.delete()
		w.gone(t)
	})
}
