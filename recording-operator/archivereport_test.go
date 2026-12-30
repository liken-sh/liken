package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// Exit status 0 doesn't prove that the audio is safe. For example,
// somebody could have replaced the outbox claim before the Job ran.
func TestASessionWithAudioIsArchivedOnlyWithACompleteReport(t *testing.T) {
	t.Parallel()
	const (
		start = `{"directory":"practice-room/2026-12-21-1915","startedAt":"2026-12-22T00:15:02.12Z","sampleRate":48000,"frames":48000,"gaps":0,"gapFrames":0,"failed":[],`
		every = `"archived":["kick.wav","overhead-left.wav","overhead-right.wav","vocal.wav","session.yaml"]`
	)
	cases := []struct {
		name, report string
		status       conditions.Status
		reason       string
		words        []string
	}{
		{"complete", start + every + `,"complete":true}`, conditions.True, reasonFilesVerified, nil},
		{"complete and shortened", start + `"archived":["kick.wav"],"shortened":true,"complete":true}`, conditions.True, reasonFilesVerified, nil},
		{"incomplete with every file", start + every + `,"complete":false}`, conditions.False, reasonMissing, []string{annotationRetryArchive}},
		{"without the field", start + every + `}`, conditions.False, reasonMissing, nil},
		{"incomplete without a track", start + `"archived":["kick.wav","overhead-left.wav","overhead-right.wav","session.yaml"],"complete":false}`, conditions.False, reasonMissing, []string{"doesn't list vocal.wav"}},
		{"complete without audio", recordsNothing(t).message, conditions.False, reasonMissing, []string{"kick.wav", "session.yaml", "recording-outbox"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.cluster.runs = []jobRun{{message: c.report}}
				w.disarm()
				r := w.recording(t)
				expect(t, r, conditionArchived, c.status, c.reason, c.words...)
				if failure := r.Status.Archive.Failure; failure != nil && failure.RetryAt != nil {
					t.Errorf("the next Job starts at %v, want it to wait for a person", failure.RetryAt)
				}
			})
		})
	}
}

// The recorder can know about audio that the operator never heard of, if
// no state arrived during the session.
func TestTheReportCanBeTheFirstNewsOfAudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recorders.setDown(true)
		w.arm(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
		if r.Status.StartedAt == nil || r.Status.Gaps == nil || *r.Status.Gaps != 3 {
			t.Errorf("the status has startedAt %v and gaps %v, want both from the report", r.Status.StartedAt, r.Status.Gaps)
		}
	})
}

// A report that nobody can read says nothing about the files, and another
// run writes a new one, so the operator doesn't need a person for it.
func TestALostReportRunsTheJobAgain(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		run   func(*testing.T) jobRun
		cause string
	}{
		{"the pod is gone", func(t *testing.T) jobRun { return jobRun{message: archives(t).message, lost: true} }, "no pod of the Job is left"},
		{"it isn't JSON", func(*testing.T) jobRun { return jobRun{message: "{"} }, "unexpected end of JSON input"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.cluster.runs = []jobRun{c.run(t), archives(t)}
				w.disarm()
				expect(t, w.recording(t), conditionArchived, conditions.False, reasonJobFailed, c.cause, "The next Job starts at")
				w.wait(2 * firstRetry)
				expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
			})
		})
	}
}

// Each Job reads every file of the session, so a report that stays
// unreadable must not start one after another.
func TestAReportThatIsNeverReadableDelaysTheNextJob(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = slices.Repeat([]jobRun{{message: "{"}}, 30)
		w.disarm()
		w.wait(24 * time.Hour)
		if got := w.api.count("create jobs "); got < 24 || got > 30 {
			t.Errorf("the operator started %d Jobs in 24 hours, want one each hour after the first few", got)
		}
	})
}

func TestASessionWithoutAudioIsFinished(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.cluster.runs = []jobRun{recordsNothing(t)}
		w.arm(t)
		w.disarm()
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonNothingRecorded, "Nothing was recorded")
		expect(t, r, conditionContinuous, conditions.Unknown, reasonNothingRecorded)
		expectPhase(t, r, recording.Finished)
		if r.Status.Archive.Directory != "" {
			t.Errorf("the status names the directory %s, which the archive doesn't have", r.Status.Archive.Directory)
		}
	})
}
