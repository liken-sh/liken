package main

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// playedUntil returns a run that archived 2 hours of audio without a gap,
// whose last sample is from a time.
func playedUntil(t *testing.T, last time.Time) jobRun {
	t.Helper()
	var report object
	if err := json.Unmarshal([]byte(readTestdata(t, "report.json")), &report); err != nil {
		t.Fatalf("decoding the recorder's example: %v", err)
	}
	report["startedAt"], report["frames"], report["gaps"], report["gapFrames"] = last.Add(-2*time.Hour), 2*3600*48000, 0, 0
	body, _ := json.Marshal(report)
	return jobRun{message: string(body)}
}

// Audio that never arrived at the end of a session is no gap, because no
// sample came after it. So the message says where the audio ends.
func TestTheContinuousConditionSaysWhereTheAudioEnds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// lost is how long the session went on without audio.
		lost time.Duration
		late string
	}{
		{"at the end of the session", 0, ""},
		{"before the end of the session", 42 * time.Minute, ", which is 42m0s before the session ended"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				expect(t, w.recording(t), conditionContinuous, conditions.True, reasonNoGaps, "so far")
				last := time.Now().UTC().Truncate(time.Second)
				w.wait(c.lost)
				w.cluster.runs = []jobRun{playedUntil(t, last)}
				w.disarm()
				got, _ := conditions.Find(w.recording(t).Status.Conditions, conditionContinuous)
				want := "The recording has no gaps up to its last sample at " + last.Format(time.RFC3339) + c.late
				if got.Status != conditions.True || got.Message != want {
					t.Errorf("Continuous is %s with the message %q, want True with %q", got.Status, got.Message, want)
				}
			})
		})
	}
}

func TestTheGapsOfAnArchivedSessionHaveAnEndToo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		got, _ := conditions.Find(w.recording(t).Status.Conditions, conditionContinuous)
		if got.Reason != reasonGapsRecorded || !strings.Contains(got.Message, "3 gaps up to its last sample at 2026-12-22T02:18:13Z") {
			t.Errorf("Continuous has the reason %s and the message %q", got.Reason, got.Message)
		}
	})
}

// An archive can take days, and new markers can come at any time later.
func TestTheEndOfASessionIsWrittenOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.disarm()
		ended := w.recording(t).Status.EndedAt
		if ended == nil || time.Since(*ended) > time.Minute {
			t.Fatalf("status.endedAt is %v, want the time of the disarm", ended)
		}
		w.wait(24 * time.Hour)
		w.restart(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		w.setMarkers("intro")
		r := w.recording(t)
		expectPhase(t, r, recording.Finished)
		if !r.Status.EndedAt.Equal(*ended) {
			t.Errorf("status.endedAt went from %v to %v", ended, r.Status.EndedAt)
		}
	})
}
