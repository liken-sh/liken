package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func (w *world) gone(t *testing.T) {
	t.Helper()
	if w.api.exists(recordingsKind, recordingKey) {
		t.Errorf("the Recording still exists: %+v", w.recording(t).Status.Conditions)
	}
}

// Deleting an armed Recording ends its session, and the object stays until
// the archive has every file.
func TestADeletedRecordingIsArchivedFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.delete()
		if w.api.exists(podsKind, recorderKey) {
			t.Error("the recorder's pod still exists")
		}
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonCopying)
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		w.gone(t)
	})
}

func TestADeletionOfAFinishedRecording(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.delete()
		w.gone(t)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}
	})
}

// Nothing was created for this Recording, so it needs no finalizer.
func TestADeletionOfAWaitingRecording(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(sourcesKind, readySource(withMute(true)))
		w.arm(t)
		w.delete()
		w.gone(t)
	})
}

func TestAFailedArchiveHoldsADeletion(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{conflicts(t)}
		w.delete()
		w.wait(24 * time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.False, "NameConflict", "vocal.wav")

		w.api.change(func(*fakeAPI) { w.cluster.runs = []jobRun{archives(t)} })
		w.annotate(annotationRetryArchive, "")
		w.gone(t)
	})
}

func TestDiscardedAudioIsDeletedAndNotArchived(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// before is what happened to the session when the person deletes it.
		before func(*world, *testing.T)
		jobs   string
	}{
		{"an armed session", func(w *world, _ *testing.T) {}, "discard"},
		{"a failed archive", func(w *world, t *testing.T) {
			w.cluster.runs = []jobRun{conflicts(t)}
			w.disarm()
		}, "archive discard"},
		{"an archive that runs", func(w *world, _ *testing.T) { w.disarm() }, "archive discard"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				c.before(w, t)
				w.annotate(annotationDiscardAudio, "true")
				w.delete()
				expect(t, w.recording(t), conditionArchived, conditions.False, reasonDiscarding, "recording-outbox")
				w.cluster.finishJob(discardKey, jobRun{message: readTestdata(t, "report-discard.json")})
				w.wait(second)
				w.gone(t)
				if got := w.commands(); got != c.jobs {
					t.Errorf("the Jobs ran %q, want %q", got, c.jobs)
				}
			})
		})
	}
}

// The annotation counts only with the value true and only for a deleted
// Recording, so a mistake doesn't lose a session.
func TestTheDiscardAnnotationAlone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		end  func(*world)
	}{
		{"the Recording is disarmed", func(w *world) {
			w.annotate(annotationDiscardAudio, "true")
			w.disarm()
		}},
		{"the value isn't true", func(w *world) {
			w.annotate(annotationDiscardAudio, "yes")
			w.delete()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				c.end(w)
				if got := w.commands(); got != "archive" {
					t.Errorf("the Jobs ran %q, want archive", got)
				}
			})
		})
	}
}

// The archive has every file, so there is nothing to discard.
func TestADiscardOfAnArchivedSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.annotate(annotationDiscardAudio, "true")
		w.delete()
		w.gone(t)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}
	})
}

func TestAFailedDiscardIsRepeated(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.annotate(annotationDiscardAudio, "true")
		w.cluster.runs = []jobRun{{exitCode: exitRetry, message: `{"failed":[{"reason":"OutboxLocked","message":"another process has the session's directory"}]}`}, recordsNothing(t)}
		w.delete()
		expect(t, w.recording(t), conditionArchived, conditions.False, "OutboxLocked", "The next Job starts at")
		w.wait(2 * firstRetry)
		w.gone(t)
	})
}

// The API server refuses a new Job in a namespace that is being deleted,
// and the outbox claim goes with the namespace. The finalizer could only
// keep the namespace forever.
func TestANamespaceThatIsDeletedIsNotHeld(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.api.change(func(a *fakeAPI) { a.terminating[namespace] = true })
		w.delete()
		w.wait(time.Minute)
		w.gone(t)
	})
}

// A failed Job is all that such a session waits for, and Kubernetes creates
// no other one in a namespace that is being deleted. A person could no
// longer fix the failure either.
func TestANamespaceIsNotHeldAfterAFailedArchive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		run  func(*testing.T) jobRun
	}{
		{"that waits for a person", conflicts},
		{"that is repeated later", func(*testing.T) jobRun { return failsToCopy() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.cluster.runs = slices.Repeat([]jobRun{c.run(t)}, 10)
				w.disarm()
				w.wait(3 * time.Hour)
				w.delete()
				w.api.change(func(a *fakeAPI) {
					a.terminating[namespace] = true
					a.requestDelete(jobsKind, archiveKey)
				})
				w.wait(second)
				w.gone(t)
			})
		})
	}
}
