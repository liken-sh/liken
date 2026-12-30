package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// The loop tries a refused status write again every ten seconds.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		writeAppliedSysctls(t)
		l, _ := testLoop(t, &refusingStatus{next: newPassAPI()}, &fakeFactsWatch{wake: make(chan struct{}, 1)})
		log := &apiservertest.Log{}
		l.objects.failures = failurelog.Lines(component, failurelog.To(log))

		runLoop(t, l, 55*time.Minute)

		for _, failure := range []string{"publishing the status of Machine node-1", "the pass did not finish"} {
			if lines := log.About(failure); len(lines) != 1 {
				t.Errorf("logged %q %d times in 55 minutes, want once", failure, len(lines))
			}
		}
		if lines := log.Lines(); len(lines) != 2 {
			t.Errorf("logged %d lines, want two:\n%q", len(lines), lines)
		}
	})
}
