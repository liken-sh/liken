package main

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// firstSample is the start of the session in recorder/testdata/state.jsonl.
var firstSample = time.Date(2026, 12, 22, 0, 15, 2, 120_000_000, time.UTC)

// saysAudio sends a state with audio of a length since a time.
func (w *world) saysAudio(started time.Time, length time.Duration) {
	w.recorders.sayText(fmt.Sprintf(`{"capturing":true,"startedAt":%q,"frames":%d,"sampleRate":48000,"gaps":0,"gapFrames":0}`,
		started.Format(time.RFC3339Nano), int64(length/time.Millisecond)*48))
	w.wait(second)
}

// archivesSince returns a run that archived everything that it found, which
// starts at a time.
func archivesSince(started time.Time) jobRun {
	return jobRun{message: fmt.Sprintf(`{"directory":"practice-room/2026-12-21-1915","complete":true,"startedAt":%q,"sampleRate":48000,"frames":172800000,"gaps":0,"gapFrames":0,"archived":["kick.wav","overhead-left.wav","overhead-right.wav","vocal.wav","session.yaml"],"failed":[]}`,
		started.Format(time.RFC3339Nano))}
}

// After a power loss, the outbox's disk can be missing while its directory
// exists. The recorder then starts the session again on another disk. The
// person has to hear about it while they can still play.
func TestARecorderThatLostTheEarlierAudioIsReported(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// next is what the recorder says after an hour of audio.
		started time.Time
		length  time.Duration
		words   string
	}{
		{"it starts again", firstSample.Add(65 * time.Minute), second, "1h5m0s"},
		{"its files are much shorter", firstSample, 20 * time.Minute, "40m0s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.arm(t)
				w.saysAudio(firstSample, time.Hour)
				w.saysAudio(c.started, c.length)
				r := w.recording(t)
				expect(t, r, conditionContinuous, conditions.False, reasonEarlierAudioMissing, c.words, outboxClaim)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if !r.Status.StartedAt.Equal(firstSample) {
					t.Errorf("startedAt moved to %v, want the first sample at %v", r.Status.StartedAt, firstSample)
				}
				if got := w.eventsOf(reasonEarlierAudioMissing); len(got) != 1 || got[0][:len("Warning")] != "Warning" {
					t.Errorf("the Events are %q, want one Warning", got)
				}

				// The rest of the session doesn't bring the audio back.
				w.saysAudio(c.started, 2*time.Hour)
				w.restart(t)
				expect(t, w.recording(t), conditionContinuous, conditions.False, reasonEarlierAudioMissing, c.words)
			})
		})
	}
}

// The recorder can be another pod, whose first state is all that the
// operator hears.
func TestAReplacedRecorderThatLostTheEarlierAudioIsReported(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.saysAudio(firstSample, time.Hour)
		w.recorders.setDown(true)
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		w.recorders.setDown(false)
		w.saysAudio(firstSample, 20*time.Minute)
		w.wait(time.Minute)
		expect(t, w.recording(t), conditionContinuous, conditions.False, reasonEarlierAudioMissing, "40m0s")
	})
}

// A crash loses what the recorder hadn't synced, which is no other disk.
func TestACrashOfTheRecorderIsNoLostStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.saysAudio(firstSample, time.Hour)
		w.saysAudio(firstSample, time.Hour-5*time.Second)
		w.saysAudio(firstSample, time.Hour+time.Minute)
		expect(t, w.recording(t), conditionContinuous, conditions.True, reasonNoGaps)
	})
}

// The archive's program sees only the volumes, so it calls the later part
// complete.
func TestAnArchiveWithoutTheStartOfTheSessionNeedsAPerson(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archivesSince(firstSample.Add(time.Hour))}
		w.disarm()
		w.wait(24 * time.Hour)
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.False, reasonEarlierAudioMissing, "1h0m0s", outboxClaim, annotationRetryArchive)
		expect(t, r, conditionContinuous, conditions.False, reasonEarlierAudioMissing)
		if !r.Status.StartedAt.Equal(firstSample) || r.Status.Archive.Failure.RetryAt != nil {
			t.Errorf("startedAt is %v and the failure %+v, want the first sample and a wait for a person", r.Status.StartedAt, r.Status.Archive.Failure)
		}
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}

		// The person mounted the disk again and moved the later part away.
		w.api.change(func(*fakeAPI) { w.cluster.runs = []jobRun{archivesSince(firstSample)} })
		w.annotate(annotationRetryArchive, "")
		r = w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
		expect(t, r, conditionContinuous, conditions.False, reasonEarlierAudioMissing)
		expectPhase(t, r, recording.Finished)
	})
}

// The person accepts the later part by deleting the Recording. The discard
// touches only the outbox.
func TestALostStartCanBeAccepted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archivesSince(firstSample.Add(time.Hour)), {message: readTestdata(t, "report-discard.json")}}
		w.disarm()
		w.annotate(annotationDiscardAudio, "true")
		w.delete()
		w.gone(t)
		if got := w.commands(); got != "archive discard" {
			t.Errorf("the Jobs ran %q, want archive discard", got)
		}
	})
}
