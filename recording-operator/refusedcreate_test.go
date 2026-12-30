package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// Only the operator sees the API server's answer to its request, so a
// person learns about a quota or a refused pod from the condition.
func TestARefusedCreateIsInTheCondition(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		resource  string
		end       func(*world)
		condition string
		object    string
	}{
		{"the recorder's pod", podsKind, func(*world) {}, conditionCapturing, "Pod tuesday-practice-recorder"},
		{"the claim", claimsKind, func(*world) {}, conditionCapturing, "ResourceClaim tuesday-practice-source"},
		{"the session file", configMapsKind, func(*world) {}, conditionCapturing, "ConfigMap tuesday-practice-"},
		{"the Job", jobsKind, (*world).disarm, conditionArchived, "Job tuesday-practice-archive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.overQuota[c.resource] = true
				w.arm(t)
				c.end(w)
				w.wait(time.Hour)
				r := w.recording(t)
				expect(t, r, c.condition, conditions.False, reasonCreateRefused, c.object, "is forbidden: exceeded quota: studio")

				w.api.change(func(a *fakeAPI) { a.overQuota = map[string]bool{} })
				w.wait(maxRefusalDelay)
				if got, _ := conditions.Find(w.recording(t).Status.Conditions, c.condition); got.Reason == reasonCreateRefused {
					t.Errorf("%s still says %q after the quota has room", c.condition, got.Message)
				}
			})
		})
	}
}

// A pod that the API server refused has recorded nothing.
func TestARefusedPodLeavesNoAudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[podsKind] = true
		w.arm(t)
		w.wait(time.Hour)
		if got := w.recording(t).Status.Recorder; got != "" {
			t.Errorf("status.recorder is %q, want none", got)
		}
		w.disarm()
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonNothingRecorded)
	})
}

// diesAfterCreatingThePod runs an operator that can't write anything after
// it has created the recorder's pod, and then ends.
func (w *world) diesAfterCreatingThePod(t *testing.T) {
	react := w.api.reacted
	w.api.reacted = func(kind, resource, key string) {
		react(kind, resource, key)
		if kind == "ADDED" && resource == podsKind {
			w.api.refusals = 1000
		}
	}
	w.arm(t)
	w.stop()
	w.api.change(func(a *fakeAPI) { a.refusals, a.reacted = 0, react })
}

// The pod records without an operator, and nothing but the outbox knows
// about its audio when it is gone.
func TestAPodThatNoOperatorSawIsArchived(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.diesAfterCreatingThePod(t)
		w.wait(2 * time.Hour)
		w.api.remove(podsKind, recorderKey)
		w.disarm()
		w.run(t)
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.False, reasonCopying)
		if r.Status.Recorder != recording.RecorderStarted {
			t.Errorf("status.recorder is %q, want Started for a pod whose end nobody saw", r.Status.Recorder)
		}
	})
}

// Every attempt writes the status before and after it, and every write
// wakes each watch of the Recordings.
func TestRefusalsInARowAreRepeatedLessOften(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[podsKind] = true
		w.arm(t)
		w.wait(10 * time.Minute)
		before := w.api.count("status ")
		w.wait(time.Hour)
		if got := w.api.count("status ") - before; got > 30 {
			t.Errorf("the operator wrote the status %d times in an hour, want at most 30", got)
		}
	})
}

// A pass for something else must not repeat a refused request.
func TestAnotherEventRepeatsNoRefusedCreate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[podsKind] = true
		w.arm(t)
		w.wait(10 * time.Minute)
		before := w.api.count("status ")
		for range 20 {
			w.api.put(studiosKind, practiceRoom())
			w.wait(second)
		}
		if got := w.api.count("status ") - before; got > 2 {
			t.Errorf("20 changes of the Studio caused %d status writes, want none", got)
		}
	})
}

// A person who has raised the quota doesn't want to wait.
func TestTheRetryAnnotationEndsTheWaitAfterARefusal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.api.change(func(a *fakeAPI) { a.overQuota[jobsKind] = true })
		w.disarm()
		w.wait(time.Hour)
		w.api.change(func(a *fakeAPI) { a.overQuota = map[string]bool{} })
		w.cluster.runs = []jobRun{archives(t)}
		w.annotate(annotationRetryArchive, "")
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
	})
}
