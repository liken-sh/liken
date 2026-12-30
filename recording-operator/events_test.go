package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// A person who describes the Recording sees what happened, and only the
// failures are warnings.
func TestTheEventsOfASession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.say(lineOneGap)
		w.cluster.runs = []jobRun{failsToCopy(), failsToCopy(), archives(t)}
		w.disarm()
		w.wait(10 * time.Minute)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
		var got []string
		for _, event := range w.api.recorded.List() {
			got = append(got, event.Type+" "+event.Reason)
		}
		for _, want := range []string{
			"Normal " + eventRecorderCreated, "Normal " + reasonSavingAudio, "Warning " + reasonGapsRecorded,
			"Normal " + reasonDisarmed, "Normal " + reasonCopying, "Warning CopyFailed", "Normal " + reasonFilesVerified,
		} {
			if !slices.Contains(got, want) {
				t.Errorf("there is no %s Event in %v", want, got)
			}
		}
		for _, unwanted := range []string{"Warning " + reasonSessionActive, "Normal " + reasonSessionActive, "Normal " + reasonNoAudioYet} {
			if slices.Contains(got, unwanted) {
				t.Errorf("there is a %s Event for a session that has just started", unwanted)
			}
		}
		failures := 0
		for _, event := range got {
			if event == "Warning CopyFailed" {
				failures++
			}
		}
		if failures != 1 {
			t.Errorf("two failed Jobs in a row posted %d Events, want 1", failures)
		}
	})
}
